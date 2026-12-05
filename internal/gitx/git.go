package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/astrojose/workstream/internal/apperr"
)

type Client struct {
	Diagnostic *log.Logger
}

func (g Client) run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// Inherited repository context (for example, from a Git hook) must
	// not override -C and redirect commands into another checkout.
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
			"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
			"GIT_IMPLICIT_WORK_TREE", "GIT_PREFIX", "GIT_SHALLOW_FILE":
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if g.Diagnostic != nil {
		g.Diagnostic.Printf("git -C %q %q", dir, args)
	}
	out, err := cmd.Output()
	if g.Diagnostic != nil && stderr.Len() > 0 {
		g.Diagnostic.Print(strings.TrimSpace(stderr.String()))
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &commandError{action: args[0], dir: dir, stderr: strings.TrimSpace(stderr.String()), cause: err}
	}
	return string(out), nil
}

type commandError struct {
	action string
	dir    string
	stderr string
	cause  error
}

func (e *commandError) Error() string {
	message := e.stderr
	if message == "" {
		message = e.cause.Error()
	}
	return fmt.Sprintf("git %s in %s: %s", e.action, e.dir, message)
}

func (e *commandError) Unwrap() error { return e.cause }

func exited(err error, code int) bool {
	var failure *exec.ExitError
	return errors.As(err, &failure) && failure.ExitCode() == code
}

func Failure(err error) error {
	var failure *commandError
	if errors.As(err, &failure) {
		return apperr.New(apperr.Git, "%v", err)
	}
	return err
}

func (g Client) ValidateBase(ctx context.Context, path string) (string, error) {
	root, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", apperr.New(apperr.Missing, "base path %q not found", path)
	}
	if err != nil {
		return "", err
	}
	gitDir, err := g.run(ctx, root, "rev-parse", "--absolute-git-dir")
	if err != nil {
		if exited(err, 128) {
			return "", apperr.New(apperr.Invalid, "%q is not a Git repository: %v", path, err)
		}
		return "", err
	}
	bare, err := g.run(ctx, root, "rev-parse", "--is-bare-repository")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(bare) == "true" {
		if filepath.Clean(trimLine(gitDir)) != root {
			return "", apperr.New(apperr.Invalid, "%q is not the root of a bare repository", path)
		}
		return root, nil
	}
	top, err := g.run(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	common, err := g.run(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if filepath.Clean(trimLine(top)) != root || filepath.Clean(trimLine(common)) != filepath.Clean(trimLine(gitDir)) {
		return "", apperr.New(apperr.Invalid, "%q must be the root of a canonical Git clone", path)
	}
	return root, nil
}

func trimLine(value string) string { return strings.TrimSuffix(value, "\n") }

func (g Client) Clone(ctx context.Context, source, target string) error {
	_, err := g.run(ctx, filepath.Dir(target), "clone", "--origin", "origin", "--no-recurse-submodules", "--", source, target)
	return err
}

// Use the configured fetch URL, so a transport rewrite does not change the
// repository identity stored in a clone.
func (g Client) OriginURL(ctx context.Context, path string) (string, error) {
	out, err := g.run(ctx, path, "config", "--local", "--null", "--get-all", "remote.origin.url")
	if exited(err, 1) {
		return "", apperr.New(apperr.Invalid, "base %q has no origin URL", path)
	}
	first, _, _ := strings.Cut(out, "\x00")
	return first, err
}

func (g Client) OriginDefaultBranch(ctx context.Context, path string) (string, error) {
	const prefix = "refs/remotes/origin/"
	out, err := g.run(ctx, path, "symbolic-ref", "--quiet", prefix+"HEAD")
	if exited(err, 1) || exited(err, 128) {
		return "", apperr.New(apperr.Invalid, "base %q has no origin default branch. Pass --default-branch", path)
	}
	if err != nil {
		return "", err
	}
	branch, ok := strings.CutPrefix(trimLine(out), prefix)
	if !ok || branch == "" || branch == "HEAD" {
		return "", apperr.New(apperr.Invalid, "base %q has an invalid origin default branch. Pass --default-branch", path)
	}
	return branch, nil
}

func (g Client) ValidateBranch(ctx context.Context, dir, branch string) error {
	if branch == "" || branch == "HEAD" || strings.HasPrefix(branch, "-") {
		return apperr.New(apperr.Invalid, "invalid branch %q", branch)
	}
	if _, err := g.run(ctx, dir, "check-ref-format", "refs/heads/"+branch); err != nil {
		if exited(err, 1) {
			return apperr.New(apperr.Invalid, "invalid branch %q", branch)
		}
		return err
	}
	return nil
}

func (g Client) Fetch(ctx context.Context, base string) (warning string, err error) {
	remotes, err := g.run(ctx, base, "remote")
	if err != nil || !slices.Contains(strings.Split(remotes, "\n"), "origin") {
		return "", err
	}
	if _, err := g.run(ctx, base, "fetch", "--prune", "origin"); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return fmt.Sprintf("fetch origin in %s failed; using local refs", base), nil
	}
	return "", nil
}

func (g Client) LocalBranch(ctx context.Context, base, branch string) (bool, error) {
	_, err := g.run(ctx, base, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if exited(err, 1) {
		return false, nil
	}
	return err == nil, err
}

// Start resolves the same base reference for provisioning, status, and merge
// checks. A full ref wins over looking up a branch in the origin namespace.
func (g Client) Start(ctx context.Context, base, branch string) (ref, commit string, err error) {
	if branch != "HEAD" && !strings.HasPrefix(branch, "refs/") {
		remote := "refs/remotes/origin/" + branch
		_, err := g.run(ctx, base, "show-ref", "--verify", "--quiet", remote)
		switch {
		case err == nil:
			branch = remote
		case !exited(err, 1):
			return "", "", err
		}
	}
	out, err := g.run(ctx, base, "rev-parse", "--verify", "--end-of-options", branch+"^{commit}")
	return branch, strings.TrimSpace(out), err
}

// HeadRef records the base currently named by HEAD so a later checkout in
// the canonical clone cannot silently change the stream's merge target.
func (g Client) HeadRef(ctx context.Context, base string) (string, error) {
	ref, err := g.run(ctx, base, "symbolic-ref", "--quiet", "HEAD")
	if exited(err, 1) {
		ref, err = g.run(ctx, base, "rev-parse", "--verify", "HEAD")
	}
	return strings.TrimSpace(ref), err
}

func (g Client) CreateBranch(ctx context.Context, base, name, start string) error {
	_, err := g.run(ctx, base, "branch", "--", name, start)
	return err
}

func (g Client) AddWorktree(ctx context.Context, base, path, branch string) error {
	_, err := g.run(ctx, base, "worktree", "add", "--", path, branch)
	return err
}

func (g Client) InitSubmodules(ctx context.Context, path string) error {
	_, err := g.run(ctx, path, "submodule", "update", "--init", "--recursive")
	return err
}

func (g Client) HasWorktree(ctx context.Context, base, path string) (bool, error) {
	out, err := g.run(ctx, base, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Split(out, "\x00"), "worktree "+path), nil
}

func (g Client) RemoveWorktree(ctx context.Context, base, path string) error {
	if _, err := g.run(ctx, base, "worktree", "remove", "--force", "--", path); err != nil {
		return err
	}
	_, err := g.run(ctx, base, "worktree", "prune")
	return err
}

func (g Client) BranchTip(ctx context.Context, base, branch string) (string, error) {
	out, err := g.run(ctx, base, "rev-parse", "--verify", "refs/heads/"+branch)
	return strings.TrimSpace(out), err
}

func (g Client) RollbackBranch(ctx context.Context, base, branch, original string) error {
	exists, err := g.LocalBranch(ctx, base, branch)
	if err != nil || !exists {
		return err
	}
	current, err := g.BranchTip(ctx, base, branch)
	if err != nil {
		return err
	}
	if current != original {
		return apperr.New(apperr.Git, "branch %q in %s changed during rollback", branch, base)
	}
	_, err = g.run(ctx, base, "branch", "-D", "--", branch)
	return err
}

func (g Client) DeleteBranch(ctx context.Context, base, branch, baseBranch string, force bool) (bool, error) {
	exists, err := g.LocalBranch(ctx, base, branch)
	if err != nil || !exists {
		return err == nil, err
	}
	if !force {
		_, start, err := g.Start(ctx, base, baseBranch)
		if err != nil {
			// A missing merge target leaves the branch intact.
			if exited(err, 128) {
				return false, nil
			}
			return false, err
		}
		_, err = g.run(ctx, base, "merge-base", "--is-ancestor", "refs/heads/"+branch, start)
		if exited(err, 1) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	_, err = g.run(ctx, base, "branch", "-D", "--", branch)
	return err == nil, err
}

// VerifyWorktree also checks a registration's on-disk checkout before removal.
func (g Client) VerifyWorktree(ctx context.Context, base, path string) error {
	worktree, err := g.run(ctx, path, "rev-parse", "--show-toplevel", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	common, err := g.run(ctx, base, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	if worktree != path+"\n"+common {
		return apperr.New(apperr.Git, "%s does not link to base %s", path, base)
	}
	return nil
}
