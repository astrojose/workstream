package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/astrojose/workstream/internal/base"
	"github.com/astrojose/workstream/internal/config"
	"github.com/astrojose/workstream/internal/stream"
)

func ensureBases(t *testing.T, f fixture) {
	const externalURL = "https://github.com/Example/External.git"
	const managedURL = "https://github.com/Example/Managed.git"
	const brokenURL = "https://github.com/Example/Broken.git"

	external := repository(t, f.root, "external")
	git(t, external, "remote", "add", "origin", "git@github.com:example/external.git")
	git(t, external, "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, external, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git(t, external, "switch", "-c", "unrelated-branch")
	write(t, filepath.Join(external, "tracked"), "local edit\n")
	before := git(t, external, "status", "--porcelain")

	result := decode[base.Ensured](t, f.ok(t, "", "base", "ensure", "external", "--repo", externalURL, "--path", external, "--submodules=false"))
	if result.Path != external || result.Action != "reused" || result.DefaultBranch != "main" || result.Submodules == nil || *result.Submodules {
		t.Fatalf("external result: %+v", result)
	}
	retry := decode[base.Ensured](t, f.ok(t, "", "base", "ensure", "external", "--repo", externalURL))
	if retry.Path != result.Path || retry.DefaultBranch != result.DefaultBranch || retry.Action != "reused" {
		t.Fatalf("external retry: %+v", retry)
	}
	f.run(t, "", 2, "base", "ensure", "wrong", "--repo", managedURL, "--path", external)
	f.run(t, "", 2, "base", "ensure", "unsafe", "--repo", "https://github.com/%2e%2e/unsafe.git")
	f.run(t, "", 3, "base", "ensure", "missing", "--repo", externalURL, "--path", filepath.Join(f.root, "absent"))
	f.run(t, "", 4, "base", "ensure", "external", "--repo", externalURL, "--default-branch", "unrelated-branch")

	origin := repository(t, f.root, "managed-origin")
	git(t, f.root, "config", "--global", "--add", "url."+origin+".insteadOf", managedURL)
	git(t, f.root, "config", "--global", "--add", "url."+filepath.Join(f.root, "missing-origin")+".insteadOf", brokenURL)
	f.run(t, "", 1, "base", "ensure", "broken", "--repo", brokenURL)
	expected := filepath.Join(f.root, "workstream-data/bases/github.com/example/managed")
	entries, err := os.ReadDir(filepath.Dir(expected))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != ".broken.lock" {
			t.Fatalf("partial clone after failure: %s", entry.Name())
		}
	}

	otherConfig := filepath.Join(f.root, "other", "config.toml")
	configs := []string{f.config, otherConfig}
	pending := make([]*exec.Cmd, len(configs))
	outputs := make([]bytes.Buffer, len(configs))
	for i, path := range configs {
		pending[i] = exec.Command(f.bin, "--config", path, "base", "ensure", "managed", "--repo", managedURL, "--json")
		pending[i].Stdout = &outputs[i]
		if err := pending[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	var actions []string
	for i, cmd := range pending {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("base ensure: %v, %s", err, &outputs[i])
		}
		var body response
		if err := json.Unmarshal(outputs[i].Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		actual := decode[base.Ensured](t, body)
		if !body.OK || actual.Path != expected || actual.DefaultBranch != "main" {
			t.Fatalf("managed clone output: %s", &outputs[i])
		}
		actions = append(actions, actual.Action)
	}
	slices.Sort(actions)
	if !slices.Equal(actions, []string{"cloned", "reused"}) {
		t.Fatalf("expected one managed clone, got %v", actions)
	}

	bases := decode[[]config.ListedBase](t, f.ok(t, "", "base", "list"))
	if len(bases) != 2 || bases[0].Alias != "external" || bases[1].Alias != "managed" {
		t.Fatalf("registered bases: %+v", bases)
	}

	f.ok(t, "", "new", "handoff", "--lease", "agent:planning")
	for _, alias := range []string{"external", "managed"} {
		f.ok(t, "", "add", alias, "-s", "handoff", "--by", "agent:planning", "--no-fetch")
	}
	status := decode[stream.Status](t, f.ok(t, "", "status", "handoff"))
	if len(status.Repos) != 2 || status.Path != filepath.Join(f.streams, "handoff") {
		t.Fatalf("prepared stream: %+v", status)
	}
	if got := git(t, external, "status", "--porcelain"); got != before || git(t, external, "branch", "--show-current") != "unrelated-branch" {
		t.Fatalf("external checkout changed: %q, previously %q", got, before)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(expected), "broken")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed clone left a base: %v", err)
	}
	f.ok(t, "", "release", "handoff", "--by", "agent:planning")
	f.ok(t, "", "claim", "handoff", "--by", "agent:execution")
	f.ok(t, "", "rm", "handoff", "--by", "agent:execution", "--delete-branches")
}
