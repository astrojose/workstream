package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/base"
	"github.com/astrojose/workstream/internal/config"
	"github.com/astrojose/workstream/internal/output"
	"github.com/astrojose/workstream/internal/store"
	"github.com/spf13/cobra"
)

func (a *application) initCmd() *cobra.Command {
	return command("init", "Initialize configuration and directories", cobra.NoArgs, func(_ *cobra.Command, _ []string) error {
		path, err := config.Path(a.configPath)
		if err != nil {
			return err
		}
		cfg, err := config.Init(path)
		if err != nil {
			return err
		}
		streams, err := cfg.StreamsPath(path)
		if err != nil {
			return err
		}
		bases, err := cfg.ManagedBasesPath(path)
		if err != nil {
			return err
		}
		a.data = map[string]string{"config_path": path, "templates_dir": config.TemplatesPath(path), "streams_dir": streams, "bases_dir": bases}
		a.human = fmt.Sprintf("Config: %s\nStreams: %s\nManaged bases: %s\n", path, streams, bases)
		return nil
	})
}

func (a *application) baseCmd() *cobra.Command {
	root := group("base", "Manage registered Git clones")
	var branch string
	var submodules bool
	add := command("add <alias> <path>", "Register a canonical Git clone", cobra.ExactArgs(2), func(cmd *cobra.Command, args []string) error {
		if err := store.Name("base alias", args[0]); err != nil {
			return err
		}
		path, err := config.Path(a.configPath)
		if err != nil {
			return err
		}
		unlock, err := config.Lock(path)
		if err != nil {
			return err
		}
		defer unlock()
		cfg, err := config.Load(path)
		if err != nil {
			return err
		}
		if _, exists := cfg.Bases[args[0]]; exists {
			return apperr.New(apperr.Exists, "base alias %q already exists", args[0])
		}
		basePath, err := cfg.ResolvePath(args[1], path, "")
		if err != nil {
			return err
		}
		basePath, err = a.git().ValidateBase(cmd.Context(), basePath)
		if err != nil {
			return err
		}
		if branch != "" && branch != "HEAD" {
			if err := a.git().ValidateBranch(cmd.Context(), basePath, branch); err != nil {
				return err
			}
		}
		base := config.Base{Path: basePath, DefaultBranch: branch}
		if cmd.Flags().Changed("submodules") {
			base.Submodules = &submodules
		}
		cfg.Bases[args[0]] = base
		if err := store.WriteTOML(path, cfg); err != nil {
			return err
		}
		a.data = config.ListedBase{Alias: args[0], Path: basePath, DefaultBranch: branch, Submodules: base.Submodules, Exists: true}
		a.human = fmt.Sprintf("Registered %s at %s\n", args[0], basePath)
		return nil
	})
	add.Flags().StringVar(&branch, "default-branch", "", "Starting branch (defaults to HEAD)")
	add.Flags().BoolVar(&submodules, "submodules", false, "Initialize submodules during checkout")

	list := command("list", "List registered bases", cobra.NoArgs, func(_ *cobra.Command, _ []string) error {
		path, err := config.Path(a.configPath)
		if err != nil {
			return err
		}
		cfg, err := config.Load(path)
		if err != nil {
			return err
		}
		bases, err := cfg.ListBases(path)
		if err != nil {
			return err
		}
		rows := [][]string{{"ALIAS", "PATH", "BASE BRANCH", "EXISTS"}}
		for _, base := range bases {
			branch := base.DefaultBranch
			if branch == "" {
				branch = "HEAD"
			}
			rows = append(rows, []string{base.Alias, base.Path, branch, strconv.FormatBool(base.Exists)})
		}
		a.data, a.human = bases, output.Table(rows)
		return nil
	})

	rm := command("rm <alias>", "Unregister a base", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		alias := args[0]
		if err := store.Name("base alias", alias); err != nil {
			return err
		}
		path, err := config.Path(a.configPath)
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return apperr.New(apperr.Missing, "base %q not found", alias)
		} else if err != nil {
			return err
		}
		unlock, err := config.Lock(path)
		if err != nil {
			return err
		}
		defer unlock()
		cfg, err := config.Load(path)
		if err != nil {
			return err
		}
		if _, exists := cfg.Bases[alias]; !exists {
			return apperr.New(apperr.Missing, "base %q not found", alias)
		}
		delete(cfg.Bases, alias)
		if err := store.WriteTOML(path, cfg); err != nil {
			return err
		}
		a.data, a.human = map[string]string{"alias": alias}, fmt.Sprintf("Unregistered %s\n", alias)
		return nil
	})

	root.AddCommand(add, a.ensureBaseCmd(), list, rm)
	return root
}

func (a *application) ensureBaseCmd() *cobra.Command {
	var opts base.EnsureOptions
	var submodules bool
	cmd := command("ensure <alias>", "Reuse or clone a verified base repository", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
		path, err := config.Path(a.configPath)
		if err != nil {
			return err
		}
		opts.Alias = args[0]
		if cmd.Flags().Changed("path") && opts.Path == "" {
			return apperr.New(apperr.Invalid, "--path cannot be empty")
		}
		if cmd.Flags().Changed("submodules") {
			opts.Submodules = &submodules
		}
		result, err := base.Ensure(cmd.Context(), path, a.git(), opts)
		if err != nil {
			return err
		}
		a.data = result
		a.human = fmt.Sprintf("Base %s %s at %s (branch %s)\n", result.Alias, result.Action, result.Path, result.DefaultBranch)
		return nil
	})
	cmd.Flags().StringVar(&opts.Repo, "repo", "", "Required HTTPS or SSH Git repository URL")
	cmd.Flags().StringVar(&opts.Path, "path", "", "Existing canonical clone to register")
	cmd.Flags().StringVar(&opts.DefaultBranch, "default-branch", "", "Starting branch (defaults to origin HEAD)")
	cmd.Flags().BoolVar(&submodules, "submodules", false, "Initialize submodules during checkout")
	return cmd
}

func (a *application) templateCmd() *cobra.Command {
	root := group("template", "Manage reusable workstream templates")
	list := command("list", "List available templates", cobra.NoArgs, func(_ *cobra.Command, _ []string) error {
		path, err := config.Path(a.configPath)
		if err != nil {
			return err
		}
		templates, err := config.ListTemplates(path)
		if err != nil {
			return err
		}
		rows := [][]string{{"TEMPLATE", "REPOS", "DESCRIPTION"}}
		for _, t := range templates {
			rows = append(rows, []string{t.Name, strconv.Itoa(len(t.Repos)), t.Description})
		}
		a.data, a.human = templates, output.Table(rows)
		return nil
	})

	show := command("show <name>", "Read a template", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		path, err := config.Path(a.configPath)
		if err != nil {
			return err
		}
		t, err := config.ReadTemplate(path, args[0])
		if err != nil {
			return err
		}
		rows := [][]string{{"ALIAS", "BASE OR PATH", "BASE BRANCH", "SUBMODULES"}}
		for _, repo := range t.Repos {
			modules := "inherit"
			if repo.Submodules != nil {
				modules = strconv.FormatBool(*repo.Submodules)
			}
			rows = append(rows, []string{repo.Alias, repo.Base + repo.Path, repo.BaseBranch, modules})
		}
		a.data, a.human = t, fmt.Sprintf("%s\n%s\n%s", t.Name, t.Description, output.Table(rows))
		return nil
	})

	var target, description string
	save := command("save <name>", "Save a stream as a template", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		name, err := resolveTarget(m, target)
		if err != nil {
			return err
		}
		t, err := m.SaveTemplate(args[0], name, description)
		if err != nil {
			return err
		}
		a.data = t
		a.human = fmt.Sprintf("Saved %s\n", filepath.Join(config.TemplatesPath(m.ConfigPath), t.Name+".toml"))
		return nil
	})
	save.Flags().StringVar(&target, "stream", "", "Source stream (defaults to the current stream)")
	save.Flags().StringVar(&description, "description", "", "Template description")
	root.AddCommand(list, show, save)
	return root
}
