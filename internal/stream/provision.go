package stream

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/config"
	"github.com/astrojose/workstream/internal/lease"
	"github.com/astrojose/workstream/internal/store"
	"golang.org/x/sync/errgroup"
)

type NewOptions struct {
	Name     string
	Template string
	// Repos are registered base aliases or repository paths, resolved like `add` arguments.
	Repos   []string
	Cwd     string
	Branch  string
	Owner   string
	NoFetch bool
}

type AddOptions struct {
	Stream     string
	Cwd        string
	Source     string
	Alias      string
	Branch     string
	BaseBranch string
	Submodules *bool
	Owner      string
	Force      bool
	NoFetch    bool
}

type Created struct {
	Path     string       `json:"path"`
	Manifest Manifest     `json:"manifest"`
	Lease    *lease.Lease `json:"lease"`
	Warnings []string     `json:"warnings"`
}

type Added struct {
	Path     string   `json:"path"`
	Repo     Repo     `json:"repo"`
	Warnings []string `json:"warnings"`
}

type provision struct {
	repo       Repo
	submodules *bool
	start      string
	attempted  bool
	warning    string
}

func (m Manager) New(ctx context.Context, opts NewOptions) (Created, error) {
	if err := store.Name("stream name", opts.Name); err != nil {
		return Created{}, err
	}
	if opts.Branch == "" {
		opts.Branch = opts.Name
	}
	if err := os.MkdirAll(m.Root, 0755); err != nil {
		return Created{}, err
	}
	root, err := filepath.EvalSymlinks(m.Root)
	if err != nil {
		return Created{}, err
	}
	m.Root = root
	if err := m.Git.ValidateBranch(ctx, m.Root, opts.Branch); err != nil {
		return Created{}, err
	}
	unlock, err := m.lock(opts.Name)
	if err != nil {
		return Created{}, err
	}
	defer unlock()
	dir := filepath.Join(m.Root, opts.Name)
	if _, err := os.Lstat(dir); err == nil {
		return Created{}, apperr.New(apperr.Exists, "stream %q already exists", opts.Name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Created{}, err
	}

	var pending []provision
	aliases := make(map[string]bool)
	queue := func(source config.TemplateRepo, from string) error {
		repo, modules, err := m.resolve(ctx, source, from, opts.Branch)
		if err != nil {
			return err
		}
		key := strings.ToLower(repo.Alias)
		if aliases[key] {
			return apperr.New(apperr.Exists, "duplicate repo alias %q", repo.Alias)
		}
		aliases[key] = true
		pending = append(pending, provision{repo: repo, submodules: modules})
		return nil
	}
	if opts.Template != "" {
		t, err := config.ReadTemplate(m.ConfigPath, opts.Template)
		if err != nil {
			return Created{}, err
		}
		for _, source := range t.Repos {
			if err := queue(source, filepath.Dir(m.ConfigPath)); err != nil {
				return Created{}, err
			}
		}
	}
	for _, arg := range opts.Repos {
		source, from := m.sourceArg(arg, opts.Cwd)
		if err := queue(source, from); err != nil {
			return Created{}, err
		}
	}

	if err := os.Mkdir(dir, 0755); err != nil {
		return Created{}, err
	}
	manifest := Manifest{
		Name: opts.Name, Template: opts.Template, Branch: opts.Branch,
		CreatedAt: time.Now().UTC().Format(time.RFC3339), Repos: make([]Repo, 0, len(pending)),
	}
	group, workerCtx := errgroup.WithContext(ctx)
	group.SetLimit(workers)
	for i := range pending {
		p := &pending[i]
		group.Go(func() error {
			return m.provision(workerCtx, dir, p, opts.NoFetch)
		})
	}
	if err := group.Wait(); err != nil {
		return Created{}, m.rollbackNew(ctx, dir, pending, err)
	}
	if err := ctx.Err(); err != nil {
		return Created{}, m.rollbackNew(ctx, dir, pending, err)
	}
	warnings := []string{}
	for _, p := range pending {
		manifest.Repos = append(manifest.Repos, p.repo)
		if p.warning != "" {
			warnings = append(warnings, p.warning)
		}
	}
	var claimed *lease.Lease
	if opts.Owner != "" {
		claimed, err = lease.Claim(dir, opts.Owner, "", false)
		if err != nil {
			return Created{}, m.rollbackNew(ctx, dir, pending, err)
		}
	}
	if err := store.WriteTOML(filepath.Join(dir, manifestFile), manifest); err != nil {
		return Created{}, m.rollbackNew(ctx, dir, pending, err)
	}
	return Created{Path: dir, Manifest: manifest, Lease: claimed, Warnings: warnings}, nil
}

func (m Manager) Add(ctx context.Context, opts AddOptions) (Added, error) {
	dir, manifest, unlock, err := m.open(opts.Stream)
	if err != nil {
		return Added{}, err
	}
	defer unlock()
	if err := lease.Check(dir, m.owner(opts.Owner), opts.Force); err != nil {
		return Added{}, err
	}
	if opts.Branch == "" {
		opts.Branch = manifest.Branch
	}
	if err := m.Git.ValidateBranch(ctx, dir, opts.Branch); err != nil {
		return Added{}, err
	}
	source, from := m.sourceArg(opts.Source, opts.Cwd)
	if opts.Alias != "" {
		source.Alias = opts.Alias
	}
	source.BaseBranch, source.Submodules = opts.BaseBranch, opts.Submodules
	repo, modules, err := m.resolve(ctx, source, from, opts.Branch)
	if err != nil {
		return Added{}, err
	}
	path := filepath.Join(dir, repo.Alias)
	for _, member := range manifest.Repos {
		if strings.EqualFold(member.Alias, repo.Alias) {
			return Added{}, apperr.New(apperr.Exists, "repo alias %q already exists", repo.Alias)
		}
	}
	if _, err := os.Lstat(path); err == nil {
		return Added{}, apperr.New(apperr.Exists, "%s already exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Added{}, err
	}
	p := provision{repo: repo, submodules: modules}
	err = m.provision(ctx, dir, &p, opts.NoFetch)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		manifest.Repos = append(manifest.Repos, p.repo)
		err = store.WriteTOML(filepath.Join(dir, manifestFile), manifest)
	}
	if err != nil {
		return Added{}, errors.Join(err, m.rollback(context.WithoutCancel(ctx), dir, p))
	}
	warnings := []string{}
	if p.warning != "" {
		warnings = append(warnings, p.warning)
	}
	return Added{Path: path, Repo: p.repo, Warnings: warnings}, nil
}

// sourceArg resolves a command-line repo argument: a registered base alias, or a path relative to cwd.
func (m Manager) sourceArg(arg, cwd string) (config.TemplateRepo, string) {
	if _, exists := m.Config.Bases[arg]; exists {
		return config.TemplateRepo{Base: arg, Alias: arg}, filepath.Dir(m.ConfigPath)
	}
	return config.TemplateRepo{Path: arg}, cwd
}

func (m Manager) provision(ctx context.Context, dir string, p *provision, skipFetch bool) error {
	repo := &p.repo
	path := filepath.Join(dir, repo.Alias)
	rel, err := filepath.Rel(dir, repo.BasePath)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return apperr.New(apperr.Invalid, "base repository %q is inside the target stream", repo.BasePath)
	}
	if !skipFetch {
		warning, err := m.Git.Fetch(ctx, repo.BasePath)
		if err != nil {
			return err
		}
		p.warning = warning
	}

	branchExists, err := m.Git.LocalBranch(ctx, repo.BasePath, repo.Branch)
	if err != nil {
		return err
	}
	var startRef string
	if !branchExists {
		startRef, _, err = m.Git.Start(ctx, repo.BasePath, repo.BaseBranch)
		if err != nil {
			return err
		}
	}
	registered, err := m.Git.HasWorktree(ctx, repo.BasePath, path)
	if err != nil {
		return err
	}
	if registered {
		return apperr.New(apperr.Exists, "Git already has a worktree registered at %s", path)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Let these two Git mutations finish if another worker fails. This lets
	// rollback identify the branch and checkout each worker actually created.
	mutation := context.WithoutCancel(ctx)
	if !branchExists {
		if err := m.Git.CreateBranch(mutation, repo.BasePath, repo.Branch, startRef); err != nil {
			return err
		}
		repo.CreatedBranch = true
		p.start, err = m.Git.BranchTip(mutation, repo.BasePath, repo.Branch)
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.attempted = true
	if err := m.Git.AddWorktree(mutation, repo.BasePath, path, repo.Branch); err != nil {
		return err
	}
	if p.submodules != nil {
		repo.Submodules = *p.submodules
	} else if _, err := os.Stat(filepath.Join(path, ".gitmodules")); err == nil {
		repo.Submodules = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if repo.Submodules {
		return m.Git.InitSubmodules(ctx, path)
	}
	return ctx.Err()
}

func (m Manager) rollbackNew(ctx context.Context, dir string, pending []provision, cause error) error {
	var cleanup error
	for _, p := range pending {
		cleanup = errors.Join(cleanup, m.rollback(context.WithoutCancel(ctx), dir, p))
	}
	if cleanup == nil {
		cleanup = os.RemoveAll(dir)
	}
	return errors.Join(cause, cleanup)
}

func (m Manager) rollback(ctx context.Context, dir string, p provision) error {
	path := filepath.Join(dir, p.repo.Alias)
	if p.attempted {
		registered, err := m.Git.HasWorktree(ctx, p.repo.BasePath, path)
		if err != nil {
			return fmt.Errorf("rollback %s: %w", path, err)
		}
		if registered {
			if err := m.Git.RemoveWorktree(ctx, p.repo.BasePath, path); err != nil {
				return fmt.Errorf("rollback %s: %w", path, err)
			}
		}
	}
	if p.repo.CreatedBranch {
		return m.Git.RollbackBranch(ctx, p.repo.BasePath, p.repo.Branch, p.start)
	}
	return nil
}
