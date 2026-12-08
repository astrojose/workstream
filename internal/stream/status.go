package stream

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/lease"
	"github.com/astrojose/workstream/internal/store"
	"golang.org/x/sync/errgroup"
)

type Status struct {
	Name        string       `json:"name"`
	Path        string       `json:"path"`
	Lease       *lease.Lease `json:"lease"`
	Repos       []RepoStatus `json:"repos"`
	ActiveRepos int          `json:"active_repos"`
}

type RepoStatus struct {
	Alias     string `json:"alias"`
	Path      string `json:"path"`
	BasePath  string `json:"base_path"`
	Branch    string `json:"branch"`
	Dirty     int    `json:"dirty_count"`
	Untracked int    `json:"untracked_count"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
	Submodule string `json:"submodules"`
	Active    bool   `json:"active"`
}

type StreamInfo struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	RepoCount int    `json:"repo_count"`
	Owner     string `json:"owner"`
}

type Summary struct {
	StreamInfo
	Clean       bool `json:"clean"`
	ActiveRepos int  `json:"active_repos"`
}

func (m Manager) Status(ctx context.Context, name string) (Status, error) {
	dir, manifest, unlock, err := m.openForRead(name)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	current, err := lease.Read(dir)
	if err != nil {
		return Status{}, err
	}
	repos, err := m.inspect(ctx, dir, manifest.Repos)
	if err != nil {
		return Status{}, err
	}
	status := Status{Name: name, Path: dir, Lease: current, Repos: repos}
	for _, repo := range repos {
		if repo.Active {
			status.ActiveRepos++
		}
	}
	return status, nil
}

func (m Manager) List(ctx context.Context, owner string, idle, metadataOnly bool) ([]Summary, error) {
	entries, err := os.ReadDir(m.Root)
	list := []Summary{}
	if errors.Is(err, os.ErrNotExist) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || store.Name("stream name", entry.Name()) != nil {
			continue
		}
		summary, match, err := m.summary(ctx, entry.Name(), owner, idle, metadataOnly)
		if errors.Is(err, os.ErrNotExist) || (err != nil && apperr.From(err).Code == apperr.Missing) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if match {
			list = append(list, summary)
		}
	}
	return list, nil
}

func (m Manager) summary(ctx context.Context, name, owner string, idle, metadataOnly bool) (Summary, bool, error) {
	dir, manifest, unlock, err := m.openForRead(name)
	if err != nil {
		return Summary{}, false, err
	}
	defer unlock()
	current, err := lease.Read(dir)
	if err != nil {
		return Summary{}, false, err
	}
	if (idle && current != nil) || (owner != "" && (current == nil || current.Owner != owner)) {
		return Summary{}, false, nil
	}
	info := StreamInfo{Name: name, Path: dir, RepoCount: len(manifest.Repos), Owner: "idle"}
	if current != nil {
		info.Owner = current.Owner
	}
	if metadataOnly {
		return Summary{StreamInfo: info}, true, nil
	}
	summary := Summary{StreamInfo: info, Clean: true}
	repos, err := m.inspect(ctx, dir, manifest.Repos)
	if err != nil {
		return Summary{}, false, err
	}
	for _, repo := range repos {
		if repo.Active {
			summary.ActiveRepos++
		}
		if repo.Dirty > 0 || repo.Untracked > 0 || repo.Submodule == "dirty" {
			summary.Clean = false
		}
	}
	return summary, true, nil
}

func (m Manager) inspect(ctx context.Context, dir string, repos []Repo) ([]RepoStatus, error) {
	status := make([]RepoStatus, len(repos))
	group, workerCtx := errgroup.WithContext(ctx)
	group.SetLimit(workers)
	for index, repo := range repos {
		group.Go(func() error {
			path := filepath.Join(dir, repo.Alias)
			if _, err := m.worktree(workerCtx, repo, path, false); err != nil {
				return err
			}
			state, err := m.Git.Status(workerCtx, path, repo.BasePath, repo.BaseBranch)
			if err != nil {
				return err
			}
			status[index] = RepoStatus{
				Alias: repo.Alias, Path: path, BasePath: repo.BasePath, Branch: state.Branch,
				Dirty: state.Dirty, Untracked: state.Untracked, Ahead: state.Ahead,
				Behind: state.Behind, Submodule: state.Submodule, Active: state.Active(),
			}
			return nil
		})
	}
	return status, group.Wait()
}
