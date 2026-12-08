package stream

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/config"
	"github.com/astrojose/workstream/internal/gitx"
	"github.com/astrojose/workstream/internal/lease"
	"github.com/astrojose/workstream/internal/store"
)

const manifestFile = "workstream.toml"
const workers = 4

type Manager struct {
	Config     config.File
	ConfigPath string
	Root       string
	Git        gitx.Client
}

type Manifest struct {
	Name      string `toml:"name" json:"name"`
	Template  string `toml:"template" json:"template"`
	Branch    string `toml:"branch" json:"branch"`
	CreatedAt string `toml:"created_at" json:"created_at"`
	Repos     []Repo `toml:"repos" json:"repos"`
}

type Repo struct {
	Alias         string `toml:"alias" json:"alias"`
	BasePath      string `toml:"base_path" json:"base_path"`
	BaseBranch    string `toml:"base_branch" json:"base_branch"`
	Branch        string `toml:"branch" json:"branch"`
	Submodules    bool   `toml:"submodules" json:"submodules"`
	CreatedBranch bool   `toml:"created_branch,omitempty" json:"created_branch"`
}

func Open(configPath string, git gitx.Client) (Manager, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return Manager{}, err
	}
	root, err := cfg.StreamsPath(configPath)
	if err != nil {
		return Manager{}, err
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	} else if !errors.Is(err, os.ErrNotExist) {
		return Manager{}, err
	}
	return Manager{Config: cfg, ConfigPath: configPath, Root: root, Git: git}, nil
}

func (m Manager) StreamName(name, cwd string) (string, error) {
	if name != "" {
		return name, store.Name("stream name", name)
	}
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(m.Root, cwd)
	if err != nil {
		return "", err
	}
	name, _, _ = strings.Cut(rel, string(filepath.Separator))
	if store.Name("stream name", name) != nil {
		return "", apperr.New(apperr.Missing, "current directory is outside a workstream")
	}
	return name, nil
}

func (m Manager) Path(name string) (string, error) {
	dir, _, unlock, err := m.openForRead(name)
	if err != nil {
		return "", err
	}
	defer unlock()
	return dir, nil
}

type Paths struct {
	Path  string   `json:"path"`
	Repos []string `json:"repos"`
}

func (m Manager) Paths(name string) (Paths, error) {
	dir, manifest, unlock, err := m.openForRead(name)
	if err != nil {
		return Paths{}, err
	}
	defer unlock()
	paths := Paths{Path: dir, Repos: make([]string, 0, len(manifest.Repos))}
	for _, repo := range manifest.Repos {
		paths.Repos = append(paths.Repos, filepath.Join(dir, repo.Alias))
	}
	return paths, nil
}

func (m Manager) Claim(name, owner, note string, force bool) (*lease.Lease, error) {
	dir, _, unlock, err := m.open(name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return lease.Claim(dir, m.owner(owner), note, force)
}

func (m Manager) Release(name, owner string, force bool) error {
	dir, _, unlock, err := m.open(name)
	if err != nil {
		return err
	}
	defer unlock()
	return lease.Release(dir, m.owner(owner), force)
}

func (m Manager) owner(owner string) string {
	if owner == "" {
		return m.Config.DefaultOwner
	}
	return owner
}

func (m Manager) lock(name string) (func(), error) {
	return store.Lock(filepath.Join(m.Root, ".locks", name))
}

func (m Manager) open(name string) (string, Manifest, func(), error) {
	return m.openLocked(name, m.lock)
}

func (m Manager) openForRead(name string) (string, Manifest, func(), error) {
	return m.openLocked(name, func(name string) (func(), error) {
		return store.ReadLock(filepath.Join(m.Root, ".locks", name))
	})
}

func (m Manager) openLocked(name string, lock func(string) (func(), error)) (string, Manifest, func(), error) {
	if err := store.Name("stream name", name); err != nil {
		return "", Manifest{}, nil, err
	}
	dir := filepath.Join(m.Root, name)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return "", Manifest{}, nil, apperr.New(apperr.Missing, "stream %q not found", name)
	} else if err != nil {
		return "", Manifest{}, nil, err
	}
	unlock, err := lock(name)
	if err != nil {
		return "", Manifest{}, nil, err
	}
	manifest, err := readManifest(dir, name)
	if err != nil {
		unlock()
		return "", Manifest{}, nil, err
	}
	return dir, manifest, unlock, nil
}

func readManifest(dir, name string) (Manifest, error) {
	path := filepath.Join(dir, manifestFile)
	streamInfo, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, apperr.New(apperr.Missing, "stream %q not found", name)
	}
	if err != nil {
		return Manifest{}, err
	}
	if !streamInfo.IsDir() {
		return Manifest{}, apperr.New(apperr.Invalid, "%s must be a real directory", dir)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, apperr.New(apperr.Missing, "stream %q has no manifest", name)
	}
	if err != nil {
		return Manifest{}, err
	}
	if !info.Mode().IsRegular() {
		return Manifest{}, apperr.New(apperr.Invalid, "%s must be a regular file", path)
	}
	var manifest Manifest
	if err := store.ReadTOML(path, &manifest); err != nil {
		return Manifest{}, err
	}
	if manifest.Name != name || manifest.Branch == "" {
		return Manifest{}, apperr.New(apperr.Invalid, "invalid name or branch in %s", path)
	}
	if _, err := time.Parse(time.RFC3339, manifest.CreatedAt); err != nil {
		return Manifest{}, apperr.New(apperr.Invalid, "invalid created_at in %s", path)
	}
	aliases := make(map[string]bool)
	for _, repo := range manifest.Repos {
		if err := validAlias(repo.Alias); err != nil {
			return Manifest{}, err
		}
		if aliases[strings.ToLower(repo.Alias)] || !filepath.IsAbs(repo.BasePath) || repo.Branch == "" || repo.BaseBranch == "" {
			return Manifest{}, apperr.New(apperr.Invalid, "invalid or duplicate repo %q in %s", repo.Alias, path)
		}
		aliases[strings.ToLower(repo.Alias)] = true
	}
	if manifest.Repos == nil {
		manifest.Repos = []Repo{}
	}
	return manifest, nil
}

func validAlias(alias string) error {
	if strings.EqualFold(alias, manifestFile) || strings.EqualFold(alias, ".lease") {
		return apperr.New(apperr.Invalid, "repo alias %q is reserved", alias)
	}
	return store.Component("repo alias", alias)
}

func (m Manager) SaveTemplate(name, target, description string) (config.Template, error) {
	_, manifest, unlock, err := m.open(target)
	if err != nil {
		return config.Template{}, err
	}
	defer unlock()
	t := config.Template{Name: name, Description: description, Repos: make([]config.TemplateRepo, 0, len(manifest.Repos))}
	for _, repo := range manifest.Repos {
		enabled := repo.Submodules
		t.Repos = append(t.Repos, config.TemplateRepo{
			Alias: repo.Alias, Path: repo.BasePath, BaseBranch: repo.BaseBranch, Submodules: &enabled,
		})
	}
	return t, config.SaveTemplate(m.ConfigPath, t)
}

func (m Manager) resolve(ctx context.Context, source config.TemplateRepo, from, branch string) (Repo, *bool, error) {
	base := config.Base{Path: source.Path}
	if source.Base != "" {
		var ok bool
		base, ok = m.Config.Bases[source.Base]
		if !ok {
			return Repo{}, nil, apperr.New(apperr.Missing, "base %q not found", source.Base)
		}
	}
	path, err := m.Config.ResolvePath(base.Path, m.ConfigPath, from)
	if err != nil {
		return Repo{}, nil, err
	}
	path, err = m.Git.ValidateBase(ctx, path)
	if err != nil {
		return Repo{}, nil, err
	}
	alias := source.Alias
	if alias == "" {
		alias = filepath.Base(path)
	}
	if err := validAlias(alias); err != nil {
		return Repo{}, nil, err
	}
	start := source.BaseBranch
	if start == "" {
		start = base.DefaultBranch
	}
	if start == "" || start == "HEAD" {
		start, err = m.Git.HeadRef(ctx, path)
		if err != nil {
			return Repo{}, nil, err
		}
	}
	submodules := source.Submodules
	if submodules == nil {
		submodules = base.Submodules
	}
	return Repo{Alias: alias, BasePath: path, BaseBranch: start, Branch: branch}, submodules, nil
}
