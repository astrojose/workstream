package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/lease"
	"github.com/astrojose/workstream/internal/stream"
)

type fixture struct {
	bin     string
	config  string
	root    string
	streams string
}

type response struct {
	OK      bool            `json:"ok"`
	Command string          `json:"command"`
	Data    json.RawMessage `json:"data"`
	Error   *apperr.Error   `json:"error"`
}

func TestCLI(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	git(t, root, "config", "--global", "user.name", "Workstream Test")
	git(t, root, "config", "--global", "user.email", "workstream@example.invalid")
	bin := filepath.Join(root, "workstream")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	tests := []struct {
		name string
		run  func(*testing.T, fixture)
	}{
		{"template lifecycle", templateLifecycle},
		{"repository activity", repositoryActivity},
		{"rollback", rollback},
		{"fetch and branches", fetchAndBranches},
		{"arguments and concurrent mutations", concurrentMutations},
		{"ensure bases and prepare a stream", ensureBases},
		{"new with repos and open", newWithReposAndOpen},
		{"version", reportVersion},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(root, strings.ReplaceAll(tc.name, " ", "-"))
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			f := fixture{bin: bin, config: filepath.Join(dir, "config.toml"), root: dir, streams: filepath.Join(dir, "streams")}
			t.Setenv("WORKSTREAM_HOME", filepath.Join(dir, "workstream-data"))
			write(t, f.config, "streams_dir = \"./streams\"\ndefault_owner = \"human:tester\"\n")
			f.ok(t, "", "init")
			tc.run(t, f)
		})
	}
}

func templateLifecycle(t *testing.T, f fixture) {
	nested := repository(t, f.root, "nested")
	module := repository(t, f.root, "module")
	git(t, module, "submodule", "add", nested, "deep/child")
	git(t, module, "commit", "-m", "Nested module")
	super := repository(t, f.root, "super")
	git(t, super, "submodule", "add", module, "vendor/with space")
	git(t, super, "commit", "-m", "Module")
	simple := repository(t, f.root, "simple")

	f.ok(t, "", "base", "add", "web", simple, "--default-branch", "main")
	f.ok(t, "", "base", "add", "api", super)
	write(t, filepath.Join(f.root, "templates", "demo.toml"), `name = "demo"
description = "Demo workstream"
[[repos]]
alias = "web"
base = "web"
[[repos]]
alias = "api"
base = "api"
`)
	shown := f.ok(t, "", "template", "show", "demo")
	if shown.Command != "template show" || !bytes.Contains(shown.Data, []byte("Demo workstream")) {
		t.Fatalf("unexpected template response: %+v", shown)
	}
	f.ok(t, "", "template", "list")
	created := decode[stream.Created](t, f.ok(t, "", "new", "feature", "-t", "demo", "-b", "feature/custom", "--lease", "agent:one", "--no-fetch"))
	if created.Lease == nil || created.Lease.Owner != "agent:one" || len(created.Manifest.Repos) != 2 {
		t.Fatalf("unexpected new response: %+v", created)
	}
	dir := filepath.Join(f.streams, "feature")
	web := filepath.Join(dir, "web")
	api := filepath.Join(dir, "api")
	child := filepath.Join(api, "vendor/with space", "deep/child")
	if data, err := os.ReadFile(filepath.Join(child, "tracked")); err != nil || string(data) != "initial\n" {
		t.Fatalf("nested submodule was not initialized: %q, %v", data, err)
	}
	pathCmd := exec.Command(f.bin, "--config", f.config, "path", "feature")
	if out, err := pathCmd.CombinedOutput(); err != nil || string(out) != dir+"\n" {
		t.Fatalf("path: %q, %v", out, err)
	}
	statusResponse := f.ok(t, child, "status")
	status := decode[stream.Status](t, statusResponse)
	if statusResponse.Command != "status" || status.Name != "feature" || status.Path != dir ||
		status.Lease == nil || status.Repos[0].Branch != "feature/custom" || status.Repos[1].Submodule != "clean" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if idle := decode[[]stream.Summary](t, f.ok(t, "", "list", "--idle")); len(idle) != 0 {
		t.Fatalf("claimed stream listed as idle: %+v", idle)
	}
	conflict := f.run(t, "", 5, "claim", "feature", "--by", "agent:other")
	if !strings.Contains(conflict.Error.Message, "agent:one") {
		t.Fatalf("missing lease owner: %+v", conflict.Error)
	}
	f.run(t, "", 5, "add", "web", "-s", "feature")
	f.run(t, "", 5, "release", "feature")
	f.run(t, "", 5, "rm", "feature")
	f.ok(t, child, "template", "save", "copy", "--description", "Saved from a nested repo")
	f.run(t, "", 4, "template", "save", "copy", "--stream", "feature")
	f.ok(t, "", "new", "disabled")
	f.ok(t, "", "add", super, "-s", "disabled", "-a", "api", "--no-submodules", "--no-fetch")
	disabled := decode[stream.Status](t, f.ok(t, "", "status", "disabled"))
	if actual := disabled.Repos[0].Submodule; actual != "uninitialized" {
		t.Fatalf("module status = %q, expected uninitialized", actual)
	}
	f.ok(t, "", "rm", "disabled", "--delete-branches")

	write(t, filepath.Join(web, "tracked"), "edited\n")
	write(t, filepath.Join(web, "new\nfile"), "untracked\n")
	write(t, filepath.Join(child, "tracked"), "edited submodule\n")
	write(t, filepath.Join(child, "new"), "untracked submodule\n")
	status = decode[stream.Status](t, f.ok(t, "", "status", "feature"))
	if status.ActiveRepos != 2 || !status.Repos[1].Active ||
		status.Repos[0].Dirty != 1 || status.Repos[0].Untracked != 1 ||
		status.Repos[1].Dirty != 1 || status.Repos[1].Submodule != "dirty" {
		t.Fatalf("dirty status: %+v", status.Repos)
	}
	results := decode[[]stream.Summary](t, f.ok(t, "", "list", "--owner", "agent:one"))
	if len(results) != 1 || results[0].Clean || results[0].RepoCount != 2 {
		t.Fatalf("list did not report dirt: %+v", results)
	}

	git(t, web, "restore", "tracked")
	if err := os.Remove(filepath.Join(web, "new\nfile")); err != nil {
		t.Fatal(err)
	}
	failure := f.run(t, "", 6, "rm", "feature", "--by", "agent:one")
	details := failure.Error.Details.(map[string]any)
	repos := details["repos"].([]any)
	if len(repos) != 1 || repos[0] != "api" {
		t.Fatalf("dirty repos: %v", repos)
	}
	if _, err := os.Stat(web); err != nil {
		t.Fatalf("rm removed a clean repo before reporting the dirty module: %v", err)
	}
	git(t, child, "restore", "tracked")
	if err := os.Remove(filepath.Join(child, "new")); err != nil {
		t.Fatal(err)
	}
	f.ok(t, child, "release", "--by", "agent:one")
	f.ok(t, "", "rm", "feature", "--delete-branches")
	for _, base := range []string{super, simple} {
		assertPruned(t, base, "feature/custom")
		if status := git(t, base, "status", "--porcelain"); status != "" {
			t.Fatalf("canonical repo changed: %s", status)
		}
	}
	f.ok(t, "", "new", "force-nested", "-t", "copy", "--no-fetch")
	forceChild := filepath.Join(f.streams, "force-nested", "api", "vendor/with space", "deep/child")
	write(t, filepath.Join(forceChild, "new"), "discard me\n")
	f.ok(t, "", "rm", "force-nested", "--force", "--delete-branches")
	assertPruned(t, super, "force-nested")
	assertPruned(t, simple, "force-nested")
	f.ok(t, "", "base", "rm", "api")
	if _, err := os.Stat(super); err != nil {
		t.Fatalf("base rm touched canonical clone: %v", err)
	}
	f.run(t, "", 3, "path", "feature")
}

func rollback(t *testing.T, f fixture) {
	good := repository(t, f.root, "good")
	bad := repository(t, f.root, "bad")
	module := repository(t, f.root, "dependency")
	git(t, bad, "submodule", "add", module, "module")
	git(t, bad, "config", "-f", ".gitmodules", "submodule.module.url", filepath.Join(f.root, "absent-remote"))
	git(t, bad, "add", ".gitmodules", "module")
	git(t, bad, "commit", "-m", "Broken submodule URL")
	git(t, bad, "config", "--remove-section", "submodule.module")

	write(t, filepath.Join(f.root, "templates", "bad.toml"),
		"name = \"bad\"\n[[repos]]\npath = \"good\"\n[[repos]]\npath = \"bad\"\n")
	f.run(t, "", 1, "new", "rollback", "-t", "bad", "--no-fetch")
	if _, err := os.Lstat(filepath.Join(f.streams, "rollback")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial stream left behind: %v", err)
	}
	for _, base := range []string{good, bad} {
		assertPruned(t, base, "rollback")
	}
	write(t, filepath.Join(f.root, "templates", "missing.toml"),
		"name = \"missing\"\n[[repos]]\npath = \"good\"\n[[repos]]\npath = \"absent-repo\"\n")
	f.run(t, "", 3, "new", "missing", "-t", "missing", "--no-fetch")
	if _, err := os.Stat(filepath.Join(f.streams, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid base created a partial stream: %v", err)
	}
	assertPruned(t, good, "missing")

	f.ok(t, "", "new", "add-rollback")
	f.run(t, "", 1, "add", bad, "-s", "add-rollback", "--no-fetch")
	status := decode[stream.Status](t, f.ok(t, "", "status", "add-rollback"))
	if len(status.Repos) != 0 {
		t.Fatalf("failed add modified the manifest: %+v", status)
	}
	if _, err := os.Stat(filepath.Join(f.streams, "add-rollback", "bad")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed add left a checkout: %v", err)
	}
	assertPruned(t, bad, "add-rollback")
}

func fetchAndBranches(t *testing.T, f fixture) {
	publisher := repository(t, f.root, "publisher")
	remote := filepath.Join(f.root, "origin.git")
	git(t, f.root, "clone", "--bare", publisher, remote)
	base := filepath.Join(f.root, "base")
	git(t, f.root, "clone", remote, base)
	initial := git(t, base, "rev-parse", "HEAD")
	git(t, publisher, "commit", "--allow-empty", "-m", "Remote change")
	git(t, publisher, "push", remote, "main")
	remoteHead := git(t, publisher, "rev-parse", "HEAD")

	f.ok(t, "", "base", "add", "remote", base, "--default-branch", "main")
	f.ok(t, "", "new", "fetched")
	result := decode[stream.Added](t, f.ok(t, "", "add", "remote", "-s", "fetched"))
	if actual := git(t, result.Path, "rev-parse", "HEAD"); actual != remoteHead || git(t, base, "rev-parse", "HEAD") != initial {
		t.Fatalf("new branch=%s remote=%s, base checkout advanced unexpectedly", actual, remoteHead)
	}
	if upstream := git(t, result.Path, "rev-parse", "--abbrev-ref", "@{upstream}"); upstream != "origin/main" {
		t.Fatalf("upstream = %q, expected origin/main", upstream)
	}
	git(t, result.Path, "commit", "--allow-empty", "-m", "Unmerged")
	view := decode[stream.Status](t, f.ok(t, "", "status", "fetched"))
	if view.Repos[0].Ahead != 1 || view.Repos[0].Behind != 0 {
		t.Fatalf("unexpected divergence: %+v", view.Repos[0])
	}
	removed := decode[stream.Removed](t, f.ok(t, "", "rm", "fetched", "--delete-branches"))
	if len(removed.RetainedBranches) != 1 || git(t, base, "branch", "--list", "fetched") == "" {
		t.Fatalf("unmerged branch was not retained: %+v", removed)
	}
	git(t, base, "remote", "set-url", "origin", filepath.Join(f.root, "offline"))
	f.ok(t, "", "new", "reuse", "-b", "fetched")
	reused := decode[stream.Added](t, f.ok(t, "", "add", "remote", "-s", "reuse"))
	if reused.Repo.CreatedBranch || len(reused.Warnings) != 1 {
		t.Fatalf("expected existing branch with fetch warning: %+v", reused)
	}
	f.ok(t, "", "new", "blocked", "-b", "fetched")
	f.run(t, "", 1, "add", "remote", "-s", "blocked", "--no-fetch")
	f.ok(t, "", "rm", "reuse", "--delete-branches", "--force")
	if git(t, base, "branch", "--list", "fetched") == "" {
		t.Fatal("rm deleted a branch from a previous stream")
	}

	f.ok(t, "", "new", "forced")
	forced := decode[stream.Added](t, f.ok(t, "", "add", "remote", "-s", "forced", "--no-fetch"))
	write(t, filepath.Join(forced.Path, "dirty"), "discard me\n")
	f.ok(t, "", "rm", "forced", "--force", "--delete-branches")
	assertPruned(t, base, "forced")

	local := repository(t, f.root, "local")
	f.ok(t, "", "new", "raw")
	raw := decode[stream.Added](t, f.ok(t, "", "add", local, "-s", "raw", "--no-fetch"))
	git(t, raw.Path, "commit", "--allow-empty", "-m", "Unmerged into original base")
	git(t, local, "switch", "-c", "another-base", "raw")
	removed = decode[stream.Removed](t, f.ok(t, "", "rm", "raw", "--delete-branches"))
	if len(removed.RetainedBranches) != 1 || git(t, local, "branch", "--list", "raw") == "" {
		t.Fatalf("changing the canonical checkout changed the merge target: %+v", removed)
	}
}

func concurrentMutations(t *testing.T, f fixture) {
	f.run(t, "", 2, "new", "foo..bar")
	f.run(t, "", 2, "add", "base", "--submodules", "--no-submodules")
	f.run(t, "", 2, "status", "--unknown")
	f.run(t, "", 3, "template", "show", "missing")
	f.ok(t, "", "new", "race")
	f.run(t, "", 4, "new", "race")
	owners := []string{"agent:one", "agent:two"}
	pending := make([]*exec.Cmd, len(owners))
	stdout := make([]bytes.Buffer, len(owners))
	for i, owner := range owners {
		pending[i] = exec.Command(f.bin, "--config", f.config, "claim", "race", "--by", owner, "--json")
		pending[i].Stdout = &stdout[i]
		if err := pending[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	var wins, conflicts int
	for i, cmd := range pending {
		err := cmd.Wait()
		var failure *exec.ExitError
		var body response
		if decodeErr := json.Unmarshal(stdout[i].Bytes(), &body); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		switch {
		case err == nil && body.OK:
			wins++
		case errors.As(err, &failure) && failure.ExitCode() == 5 && body.Error.Code == apperr.Lease:
			conflicts++
		default:
			t.Fatalf("unexpected concurrent claim: %v %s", err, &stdout[i])
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("concurrent claim wins=%d conflicts=%d", wins, conflicts)
	}
	f.ok(t, "", "release", "race", "--force")
	lease := decode[lease.Lease](t, f.ok(t, "", "claim", "race", "--note", "hello"))
	if lease.Owner != "human:tester" || lease.Note != "hello" {
		t.Fatalf("default claim: %+v", lease)
	}
	f.ok(t, "", "release", "race")
	first := repository(t, f.root, "first")
	second := repository(t, f.root, "second repo")
	for i, path := range []string{first, second} {
		pending[i] = exec.Command(f.bin, "--config", f.config, "add", path, "-s", "race", "--no-fetch")
		if err := pending[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range pending {
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	if status := decode[stream.Status](t, f.ok(t, "", "status", "race")); len(status.Repos) != 2 {
		t.Fatalf("concurrent adds lost a repo: %+v", status)
	}
	cmd := exec.Command(f.bin, "--config", f.config, "status", "race", "--json", "--verbose")
	cmd.Env = append(os.Environ(), "GIT_DIR="+filepath.Join(first, ".git"))
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil || !json.Valid(out) || !strings.Contains(diagnostics.String(), "git -C") {
		t.Fatalf("verbose status with inherited GIT_DIR: %v, stdout %s, stderr %s", err, out, &diagnostics)
	}
	f.ok(t, "", "rm", "race", "--delete-branches")
}

func newWithReposAndOpen(t *testing.T, f fixture) {
	repository(t, f.root, "web")
	api := repository(t, f.root, "api")
	f.ok(t, "", "base", "add", "svc", api, "--default-branch", "main")

	created := decode[stream.Created](t, f.ok(t, f.root, "new", "quick", "web", "svc", "--no-fetch"))
	var aliases []string
	for _, repo := range created.Manifest.Repos {
		aliases = append(aliases, repo.Alias)
		if branch := strings.TrimSpace(git(t, filepath.Join(created.Path, repo.Alias), "branch", "--show-current")); branch != "quick" {
			t.Fatalf("%s branch = %q, want quick", repo.Alias, branch)
		}
	}
	if strings.Join(aliases, ",") != "web,svc" {
		t.Fatalf("repos = %v, want web,svc", aliases)
	}

	f.run(t, f.root, 4, "new", "dup", "web", "web", "--no-fetch")
	if _, err := os.Stat(filepath.Join(f.streams, "dup")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("duplicate repos left a stream behind: %v", err)
	}

	log := filepath.Join(f.root, "opened")
	editor := filepath.Join(f.root, "editor")
	write(t, editor, "#!/bin/sh\nprintf '%s\\n' \"$@\" >> "+log+"\n")
	if err := os.Chmod(editor, 0700); err != nil {
		t.Fatal(err)
	}
	f.ok(t, "", "open", "quick", "--with", editor)
	f.ok(t, filepath.Join(created.Path, "web"), "open", "--with", editor)
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := created.Path + "\n" + created.Path + "\n"; string(data) != want {
		t.Fatalf("editor args = %q, want %q", data, want)
	}
}

func reportVersion(t *testing.T, f fixture) {
	body := f.ok(t, "", "version")
	if got := decode[map[string]string](t, body)["version"]; body.Command != "version" || got == "" {
		t.Fatalf("version payload: command=%q version=%q", body.Command, got)
	}
}

func (f fixture) ok(t *testing.T, dir string, args ...string) response {
	t.Helper()
	return f.run(t, dir, 0, args...)
}

func (f fixture) run(t *testing.T, dir string, exit int, args ...string) response {
	t.Helper()
	argv := append([]string{"--config", f.config}, args...)
	cmd := exec.Command(f.bin, append(argv, "--json")...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var actual int
	if err != nil {
		var failure *exec.ExitError
		if !errors.As(err, &failure) {
			t.Fatal(err)
		}
		actual = failure.ExitCode()
	}
	if actual != exit || stderr.Len() > 0 {
		t.Fatalf("%v exit=%d want=%d stdout=%s stderr=%s", args, actual, exit, out, &stderr)
	}
	decoder := json.NewDecoder(bytes.NewReader(out))
	var body response
	if err := decoder.Decode(&body); err != nil {
		t.Fatalf("%v produced %q: %v", args, out, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		t.Fatalf("%v produced more than one JSON value: %s", args, out)
	}
	if body.OK != (exit == 0) || (exit > 0 && (body.Error == nil || body.Error.ExitCode() != exit || string(body.Data) != "null")) {
		t.Fatalf("%v unexpected payload: %s", args, out)
	}
	return body
}

func decode[T any](t *testing.T, body response) T {
	t.Helper()
	var result T
	if err := json.Unmarshal(body.Data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func repositoryActivity(t *testing.T, f fixture) {
	base := repository(t, f.root, "base")
	f.ok(t, "", "new", "activity")
	f.ok(t, "", "add", base, "--stream", "activity", "--alias", "repo", "--no-fetch")
	path := filepath.Join(f.streams, "activity", "repo")

	assertActivity := func(want int, clean bool) {
		t.Helper()
		status := decode[stream.Status](t, f.ok(t, "", "status", "activity"))
		if status.ActiveRepos != want || len(status.Repos) != 1 || status.Repos[0].Active != (want > 0) {
			t.Fatalf("status activity = %+v, want %d active", status, want)
		}
		list := decode[[]stream.Summary](t, f.ok(t, "", "list"))
		if len(list) != 1 || list[0].ActiveRepos != want || list[0].Clean != clean {
			t.Fatalf("list activity = %+v, want %d active and clean=%t", list, want, clean)
		}
	}
	assertActivity(0, true)
	write(t, filepath.Join(path, "tracked"), "edited\n")
	assertActivity(1, false)
	git(t, path, "restore", "tracked")
	write(t, filepath.Join(path, "new"), "untracked\n")
	assertActivity(1, false)
	git(t, path, "add", "new")
	git(t, path, "commit", "-m", "Add a file")
	assertActivity(1, true)

	cmd := exec.Command(f.bin, "--config", f.config, "list")
	if out, err := cmd.CombinedOutput(); err != nil || !bytes.Contains(out, []byte("1/1 active")) {
		t.Fatalf("human list: %q, %v", out, err)
	}

	f.ok(t, "", "claim", "activity", "--by", "agent:tester")
	t.Setenv("PATH", f.root) // Manifest reads must also work when Git is unavailable.
	paths := decode[stream.Paths](t, f.ok(t, "", "path", "--repos", "activity"))
	if paths.Path != filepath.Dir(path) || len(paths.Repos) != 1 || paths.Repos[0] != path {
		t.Fatalf("manifest checkout paths: %+v", paths)
	}
	body := f.ok(t, "", "list", "--metadata-only", "--owner", "agent:tester")
	info := decode[[]stream.StreamInfo](t, body)
	want := stream.StreamInfo{Name: "activity", Path: filepath.Dir(path), Owner: "agent:tester", RepoCount: 1}
	if len(info) != 1 || info[0] != want || bytes.Contains(body.Data, []byte(`"clean"`)) ||
		bytes.Contains(body.Data, []byte(`"active_repos"`)) {
		t.Fatalf("metadata-only list: %s", body.Data)
	}
	if idle := decode[[]stream.StreamInfo](t, f.ok(t, "", "list", "--metadata-only", "--idle")); len(idle) != 0 {
		t.Fatalf("claimed stream listed as idle: %+v", idle)
	}
}

func repository(t *testing.T, root, name string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	git(t, root, "init", "-b", "main", dir)
	write(t, filepath.Join(dir, "tracked"), "initial\n")
	git(t, dir, "add", "tracked")
	git(t, dir, "commit", "-m", "Initial")
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertPruned(t *testing.T, base, branch string) {
	t.Helper()
	if output := git(t, base, "worktree", "list", "--porcelain"); strings.Count(output, "worktree ") != 1 {
		t.Fatalf("leftover worktree at %s:\n%s", base, output)
	}
	if output := git(t, base, "branch", "--list", branch); output != "" {
		t.Fatalf("leftover branch at %s: %s", base, output)
	}
}
