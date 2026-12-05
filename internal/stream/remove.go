package stream

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/lease"
)

type RemoveOptions struct {
	Name           string
	Owner          string
	Force          bool
	DeleteBranches bool
}

type Removed struct {
	Name             string   `json:"name"`
	Path             string   `json:"path"`
	RetainedBranches []string `json:"retained_branches"`
}

func (m Manager) Remove(ctx context.Context, opts RemoveOptions) (Removed, error) {
	dir, manifest, unlock, err := m.open(opts.Name)
	if err != nil {
		return Removed{}, err
	}
	defer unlock()
	if err := lease.Check(dir, m.owner(opts.Owner), opts.Force); err != nil {
		return Removed{}, err
	}
	registered := make([]bool, len(manifest.Repos))
	dirty := []string{}
	for index, repo := range manifest.Repos {
		path := filepath.Join(dir, repo.Alias)
		registered[index], err = m.worktree(ctx, repo, path, true)
		if err != nil {
			return Removed{}, err
		}
		if opts.Force || !registered[index] {
			continue
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return Removed{}, err
		}
		state, err := m.Git.Changes(ctx, path)
		if err != nil {
			return Removed{}, err
		}
		if !state.Clean() {
			dirty = append(dirty, repo.Alias)
		}
	}
	if len(dirty) > 0 {
		failure := apperr.New(apperr.Dirty, "dirty worktrees block removal of %q", opts.Name)
		failure.Details = map[string][]string{"repos": dirty}
		return Removed{}, failure
	}

	result := Removed{Name: opts.Name, Path: dir, RetainedBranches: []string{}}
	for index, repo := range manifest.Repos {
		if err := ctx.Err(); err != nil {
			return Removed{}, err
		}
		if registered[index] {
			path := filepath.Join(dir, repo.Alias)
			if err := m.Git.RemoveWorktree(context.WithoutCancel(ctx), repo.BasePath, path); err != nil {
				return Removed{}, err
			}
		}
	}
	if opts.DeleteBranches {
		for _, repo := range manifest.Repos {
			if !repo.CreatedBranch {
				continue
			}
			deleted, err := m.Git.DeleteBranch(ctx, repo.BasePath, repo.Branch, repo.BaseBranch, opts.Force)
			if err != nil {
				return Removed{}, err
			}
			if !deleted {
				result.RetainedBranches = append(result.RetainedBranches, repo.Alias+":"+repo.Branch)
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return Removed{}, err
	}
	return result, nil
}

func (m Manager) worktree(ctx context.Context, repo Repo, path string, allowMissing bool) (bool, error) {
	registered, err := m.Git.HasWorktree(ctx, repo.BasePath, path)
	if err != nil {
		return false, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) && allowMissing {
		return registered, nil
	}
	if err != nil {
		return false, err
	}
	if !registered || !info.IsDir() {
		return false, apperr.New(apperr.Git, "%s is not the registered worktree for %s", path, repo.BasePath)
	}
	return true, m.Git.VerifyWorktree(ctx, repo.BasePath, path)
}
