package base

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/config"
	"github.com/astrojose/workstream/internal/gitx"
	"github.com/astrojose/workstream/internal/store"
)

type EnsureOptions struct {
	Alias         string
	Repo          string
	Path          string
	DefaultBranch string
	Submodules    *bool
}

type Ensured struct {
	Alias         string `json:"alias"`
	Repo          string `json:"repo"`
	Path          string `json:"path"`
	DefaultBranch string `json:"default_branch"`
	Submodules    *bool  `json:"submodules,omitempty"`
	Action        string `json:"action"`
}

func Ensure(ctx context.Context, configPath string, git gitx.Client, opts EnsureOptions) (Ensured, error) {
	if err := store.Name("base alias", opts.Alias); err != nil {
		return Ensured{}, err
	}
	key, err := repositoryKey(opts.Repo)
	if err != nil {
		return Ensured{}, err
	}

	unlock, err := config.Lock(configPath)
	if err != nil {
		return Ensured{}, err
	}
	defer unlock()
	cfg, err := config.Load(configPath)
	if err != nil {
		return Ensured{}, err
	}
	if opts.DefaultBranch != "" {
		if err := git.ValidateBranch(ctx, filepath.Dir(configPath), opts.DefaultBranch); err != nil {
			return Ensured{}, err
		}
	}

	record, registered := cfg.Bases[opts.Alias]
	var selected, target string
	action := "reused"
	switch {
	case registered:
		selected, err = cfg.ResolvePath(record.Path, configPath, filepath.Dir(configPath))
	case opts.Path != "":
		selected, err = cfg.ResolvePath(opts.Path, configPath, "")
	default:
		var root string
		root, err = cfg.ManagedBasesPath(configPath)
		if err == nil {
			target = filepath.Join(root, key)
			selected = target
		}
	}
	if err != nil {
		return Ensured{}, err
	}

	if target != "" {
		unlockBase, err := store.Lock(filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".lock"))
		if err != nil {
			return Ensured{}, err
		}
		defer unlockBase()
		if info, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
			selected, err = os.MkdirTemp(filepath.Dir(target), ".clone-")
			if err != nil {
				return Ensured{}, err
			}
			defer os.RemoveAll(selected)
			if err := git.Clone(ctx, opts.Repo, selected); err != nil {
				return Ensured{}, err
			}
			action = "cloned"
		} else if err != nil {
			return Ensured{}, err
		} else if !info.IsDir() {
			return Ensured{}, apperr.New(apperr.Exists, "managed base path %q is already occupied", target)
		}
	}

	canonical, err := git.ValidateBase(ctx, selected)
	if err != nil {
		return Ensured{}, err
	}
	if registered && opts.Path != "" {
		requested, err := cfg.ResolvePath(opts.Path, configPath, "")
		if err != nil {
			return Ensured{}, err
		}
		requested, err = filepath.EvalSymlinks(requested)
		if errors.Is(err, os.ErrNotExist) {
			return Ensured{}, apperr.New(apperr.Missing, "base path %q not found", opts.Path)
		}
		if err != nil {
			return Ensured{}, err
		}
		if requested != canonical {
			return Ensured{}, apperr.New(apperr.Exists, "base alias %q already points to %s", opts.Alias, canonical)
		}
	}
	origin, err := git.OriginURL(ctx, canonical)
	if err != nil {
		return Ensured{}, err
	}
	actual, err := repositoryKey(origin)
	if err != nil || actual != key {
		return Ensured{}, apperr.New(apperr.Invalid, "origin of base %q does not match %s", canonical, key)
	}
	if err := resolveSettings(ctx, git, canonical, opts, &record); err != nil {
		return Ensured{}, err
	}
	if err := ctx.Err(); err != nil {
		return Ensured{}, err
	}

	if action == "cloned" {
		if err := os.Rename(selected, target); err != nil {
			return Ensured{}, err
		}
		canonical = filepath.Join(filepath.Dir(canonical), filepath.Base(target))
	}
	if !registered {
		record.Path = canonical
	}
	if record != cfg.Bases[opts.Alias] {
		cfg.Bases[opts.Alias] = record
		if err := store.WriteTOML(configPath, cfg); err != nil {
			return Ensured{}, err
		}
	}
	return Ensured{Alias: opts.Alias, Repo: key, Path: canonical, DefaultBranch: record.DefaultBranch, Submodules: record.Submodules, Action: action}, nil
}

func resolveSettings(ctx context.Context, git gitx.Client, path string, opts EnsureOptions, record *config.Base) error {
	if record.DefaultBranch == "" || record.DefaultBranch == "HEAD" {
		record.DefaultBranch = opts.DefaultBranch
		if record.DefaultBranch == "" {
			var err error
			record.DefaultBranch, err = git.OriginDefaultBranch(ctx, path)
			if err != nil {
				return err
			}
		}
	} else if opts.DefaultBranch != "" && opts.DefaultBranch != record.DefaultBranch {
		return apperr.New(apperr.Exists, "base alias %q already uses default branch %q", opts.Alias, record.DefaultBranch)
	}

	if record.Submodules == nil {
		record.Submodules = opts.Submodules
	} else if opts.Submodules != nil && *opts.Submodules != *record.Submodules {
		return apperr.New(apperr.Exists, "base alias %q already has a different submodules setting", opts.Alias)
	}
	return nil
}
