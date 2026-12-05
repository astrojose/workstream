package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/astrojose/workstream/internal/apperr"
)

func TestPathsAndInit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("WORKSTREAM_HOME", "")
	path, err := Path("")
	if err != nil || path != filepath.Join(home, ".config/workstream/config.toml") {
		t.Fatalf("default config path = %q, %v", path, err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	path, err = Path("")
	if err != nil || path != filepath.Join(home, "xdg/workstream/config.toml") {
		t.Fatalf("XDG config path = %q, %v", path, err)
	}
	cfg, err := Init(path)
	if err != nil {
		t.Fatal(err)
	}
	streams, err := cfg.StreamsPath(path)
	if err != nil || streams != filepath.Join(home, ".workstreams/streams") {
		t.Fatalf("default streams path = %q, %v", streams, err)
	}
	bases, err := cfg.ManagedBasesPath(path)
	if err != nil || bases != filepath.Join(home, ".workstreams/bases") {
		t.Fatalf("default bases path = %q, %v", bases, err)
	}
	for _, dir := range []string{TemplatesPath(path), streams, bases} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("init did not create %s: %v", dir, err)
		}
	}
	t.Setenv("WORKSTREAM_HOME", "~/workstream-data")
	if streams, err := cfg.StreamsPath(path); err != nil || streams != filepath.Join(home, "workstream-data/streams") {
		t.Fatalf("environment streams path = %q, %v", streams, err)
	}
	if bases, err := cfg.ManagedBasesPath(path); err != nil || bases != filepath.Join(home, "workstream-data/bases") {
		t.Fatalf("environment bases path = %q, %v", bases, err)
	}
	original := []byte("streams_dir = \"./active\"\nbases_dir = \"~/bases\"\n[bases.web]\npath = \"frontend\"\nsubmodules = false\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Init(path)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(path); err != nil || string(text) != string(original) {
		t.Fatalf("init changed existing config: %s, %v", text, err)
	}
	if streams, err := cfg.StreamsPath(path); err != nil || streams != filepath.Join(filepath.Dir(path), "active") {
		t.Fatalf("configured streams path = %q, %v", streams, err)
	}
	if bases, err := cfg.ManagedBasesPath(path); err != nil || bases != filepath.Join(home, "bases") {
		t.Fatalf("configured bases path = %q, %v", bases, err)
	}
	web := cfg.Bases["web"]
	if web.Submodules == nil || *web.Submodules {
		t.Fatalf("explicit false was lost: %+v", web)
	}
	resolved, err := cfg.ResolvePath(web.Path, path, home)
	if err != nil || resolved != filepath.Join(home, "bases/frontend") {
		t.Fatalf("relative base path = %q, %v", resolved, err)
	}
}

func TestTemplateValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "config.toml")
	templates := TemplatesPath(path)
	if err := os.Mkdir(templates, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(templates, "test.toml")
	tests := []struct {
		name string
		toml string
		code apperr.Code
	}{
		{"valid", "name = \"test\"\n[[repos]]\npath = \"~/bases/frontend\"\n", ""},
		{"both sources", "name = \"test\"\n[[repos]]\npath = \"repo\"\nbase = \"base\"\n", apperr.Invalid},
		{"no source", "name = \"test\"\n[[repos]]\nalias = \"repo\"\n", apperr.Invalid},
		{"duplicate alias", "name = \"test\"\n[[repos]]\nalias = \"repo\"\nbase = \"a\"\n[[repos]]\nalias = \"repo\"\nbase = \"b\"\n", apperr.Exists},
		{"escaping alias", "name = \"test\"\n[[repos]]\nalias = \"../repo\"\nbase = \"a\"\n", apperr.Invalid},
		{"unknown field", "name = \"test\"\n[[repos]]\npath = \"repo\"\nsubmodule = true\n", apperr.Invalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.toml), 0600); err != nil {
				t.Fatal(err)
			}
			template, err := ReadTemplate(path, "test")
			if tc.code != "" {
				if err == nil || apperr.From(err).Code != tc.code {
					t.Fatalf("wanted %s, got %v", tc.code, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := (File{}).ResolvePath(template.Repos[0].Path, path, home)
			if err != nil || resolved != filepath.Join(home, "bases/frontend") {
				t.Fatalf("template path = %q, %v", resolved, err)
			}
		})
	}
}
