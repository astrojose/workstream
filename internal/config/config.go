package config

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/store"
)

type File struct {
	StreamsDir   string          `toml:"streams_dir,omitempty"`
	BasesDir     string          `toml:"bases_dir,omitempty"`
	DefaultOwner string          `toml:"default_owner,omitempty"`
	Bases        map[string]Base `toml:"bases"`
}

type Base struct {
	Path          string `toml:"path" json:"path"`
	DefaultBranch string `toml:"default_branch,omitempty" json:"default_branch"`
	Submodules    *bool  `toml:"submodules,omitempty" json:"submodules,omitempty"`
}

type Template struct {
	Name        string         `toml:"name" json:"name"`
	Description string         `toml:"description,omitempty" json:"description"`
	Repos       []TemplateRepo `toml:"repos" json:"repos"`
}

type TemplateRepo struct {
	Alias      string `toml:"alias,omitempty" json:"alias,omitempty"`
	Base       string `toml:"base,omitempty" json:"base,omitempty"`
	Path       string `toml:"path,omitempty" json:"path,omitempty"`
	BaseBranch string `toml:"base_branch,omitempty" json:"base_branch,omitempty"`
	Submodules *bool  `toml:"submodules,omitempty" json:"submodules,omitempty"`
}

func Path(override string) (string, error) {
	if override != "" {
		return store.Absolute(override, "")
	}
	home := os.Getenv("XDG_CONFIG_HOME")
	if home == "" {
		home = "~/.config"
	}
	dir, err := store.Absolute(home, "")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "workstream", "config.toml"), nil
}

func Load(path string) (File, error) {
	cfg := File{Bases: make(map[string]Base)}
	if err := store.ReadTOML(path, &cfg); err != nil && !errors.Is(err, os.ErrNotExist) {
		return File{}, err
	}
	if cfg.StreamsDir != "" && strings.TrimSpace(cfg.StreamsDir) == "" {
		return File{}, apperr.New(apperr.Invalid, "streams_dir cannot be blank")
	}
	for alias, base := range cfg.Bases {
		if err := store.Name("base alias", alias); err != nil {
			return File{}, err
		}
		if base.Path == "" {
			return File{}, apperr.New(apperr.Invalid, "missing path for base %q", alias)
		}
	}
	return cfg, nil
}

func Init(path string) (File, error) {
	unlock, err := Lock(path)
	if err != nil {
		return File{}, err
	}
	defer unlock()
	cfg, err := Load(path)
	if err != nil {
		return File{}, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if account, err := user.Current(); err == nil {
			cfg.DefaultOwner = "human:" + account.Username
		}
		if err := store.WriteTOML(path, cfg); err != nil {
			return File{}, err
		}
	} else if err != nil {
		return File{}, err
	}
	streams, err := cfg.StreamsPath(path)
	if err != nil {
		return File{}, err
	}
	bases, err := cfg.ManagedBasesPath(path)
	if err != nil {
		return File{}, err
	}
	for _, dir := range []string{TemplatesPath(path), streams, bases} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return File{}, err
		}
	}
	return cfg, nil
}

func Lock(path string) (func(), error) { return store.Lock(path + ".lock") }

func (cfg File) StreamsPath(path string) (string, error) {
	return dataPath(cfg.StreamsDir, path, "streams")
}

func (cfg File) ManagedBasesPath(path string) (string, error) {
	return dataPath(cfg.BasesDir, path, "bases")
}

func dataPath(override, configPath, directory string) (string, error) {
	if override != "" {
		return store.Absolute(override, filepath.Dir(configPath))
	}
	home := os.Getenv("WORKSTREAM_HOME")
	if home == "" {
		home = "~/.workstreams"
	}
	if !filepath.IsAbs(home) && home != "~" && !strings.HasPrefix(home, "~/") {
		return "", apperr.New(apperr.Invalid, "WORKSTREAM_HOME must be an absolute path or start with ~/")
	}
	return store.Absolute(filepath.Join(home, directory), "")
}

func (cfg File) ResolvePath(value, configPath, relativeTo string) (string, error) {
	if cfg.BasesDir != "" {
		var err error
		relativeTo, err = store.Absolute(cfg.BasesDir, filepath.Dir(configPath))
		if err != nil {
			return "", err
		}
	}
	return store.Absolute(value, relativeTo)
}

func TemplatesPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "templates")
}

func ReadTemplate(configPath, name string) (Template, error) {
	if err := store.Name("template name", name); err != nil {
		return Template{}, err
	}
	path := filepath.Join(TemplatesPath(configPath), name+".toml")
	var t Template
	if err := store.ReadTOML(path, &t); errors.Is(err, os.ErrNotExist) {
		return Template{}, apperr.New(apperr.Missing, "template %q not found", name)
	} else if err != nil {
		return Template{}, err
	}
	if t.Name != name {
		return Template{}, apperr.New(apperr.Invalid, "%s: expected template name %q", path, name)
	}
	aliases := make(map[string]bool)
	for _, repo := range t.Repos {
		if (repo.Base == "") == (repo.Path == "") {
			return Template{}, apperr.New(apperr.Invalid, "%s: each repo requires exactly one of base or path", path)
		}
		if repo.Alias != "" {
			if err := store.Component("repo alias", repo.Alias); err != nil {
				return Template{}, err
			}
			if aliases[repo.Alias] {
				return Template{}, apperr.New(apperr.Exists, "duplicate repo alias %q in template %q", repo.Alias, name)
			}
			aliases[repo.Alias] = true
		}
	}
	if t.Repos == nil {
		t.Repos = []TemplateRepo{}
	}
	return t, nil
}

func ListTemplates(configPath string) ([]Template, error) {
	result := []Template{}
	entries, err := os.ReadDir(TemplatesPath(configPath))
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".toml")
		if entry.IsDir() || name == entry.Name() || strings.HasPrefix(name, ".") {
			continue
		}
		template, err := ReadTemplate(configPath, name)
		if err != nil {
			return nil, err
		}
		result = append(result, template)
	}
	return result, nil
}

func SaveTemplate(configPath string, t Template) error {
	if err := store.Name("template name", t.Name); err != nil {
		return err
	}
	unlock, err := Lock(configPath)
	if err != nil {
		return err
	}
	defer unlock()
	dir := TemplatesPath(configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	path := filepath.Join(dir, t.Name+".toml")
	if _, err := os.Lstat(path); err == nil {
		return apperr.New(apperr.Exists, "template %q already exists", t.Name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return store.WriteTOML(path, t)
}

type ListedBase struct {
	Alias         string `json:"alias"`
	Path          string `json:"path"`
	DefaultBranch string `json:"default_branch"`
	Submodules    *bool  `json:"submodules,omitempty"`
	Exists        bool   `json:"exists"`
}

func (cfg File) ListBases(configPath string) ([]ListedBase, error) {
	bases := make([]ListedBase, 0, len(cfg.Bases))
	for alias, base := range cfg.Bases {
		path, err := cfg.ResolvePath(base.Path, configPath, filepath.Dir(configPath))
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		bases = append(bases, ListedBase{alias, path, base.DefaultBranch, base.Submodules, info != nil && info.IsDir()})
	}
	sort.Slice(bases, func(i, j int) bool { return bases[i].Alias < bases[j].Alias })
	return bases, nil
}
