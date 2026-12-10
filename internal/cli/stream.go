package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/output"
	"github.com/astrojose/workstream/internal/stream"
	"github.com/spf13/cobra"
)

func (a *application) newCmd() *cobra.Command {
	var opts stream.NewOptions
	cmd := command("new <name> [base-or-path...]", "Create a workstream, optionally with repos", cobra.MinimumNArgs(1), func(cmd *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		opts.Name, opts.Repos = args[0], args[1:]
		if opts.Cwd, err = os.Getwd(); err != nil {
			return err
		}
		result, err := m.New(cmd.Context(), opts)
		if err != nil {
			return err
		}
		human := fmt.Sprintf("Created %s\n", result.Path)
		for _, repo := range result.Manifest.Repos {
			human += fmt.Sprintf("  %s on %s\n", repo.Alias, repo.Branch)
		}
		a.data, a.human, a.warnings = result, human, result.Warnings
		return nil
	})
	flags := cmd.Flags()
	flags.StringVarP(&opts.Template, "template", "t", "", "Template to populate")
	flags.StringVarP(&opts.Branch, "branch", "b", "", "Worktree branch (defaults to the stream name)")
	flags.StringVar(&opts.Owner, "lease", "", "Claim the stream as this owner")
	flags.BoolVar(&opts.NoFetch, "no-fetch", false, "Skip fetching origin")
	return cmd
}

func (a *application) addCmd() *cobra.Command {
	var opts stream.AddOptions
	var target string
	var enable, disable bool
	cmd := command("add <base-or-path>", "Add a Git worktree to a stream", func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("submodules") && cmd.Flags().Changed("no-submodules") {
			return apperr.New(apperr.Invalid, "--submodules and --no-submodules are mutually exclusive")
		}
		return cobra.ExactArgs(1)(cmd, args)
	}, func(cmd *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		opts.Stream, err = resolveTarget(m, target)
		if err != nil {
			return err
		}
		opts.Cwd, err = os.Getwd()
		if err != nil {
			return err
		}
		opts.Source = args[0]
		if cmd.Flags().Changed("submodules") {
			opts.Submodules = &enable
		} else if cmd.Flags().Changed("no-submodules") {
			value := !disable
			opts.Submodules = &value
		}
		result, err := m.Add(cmd.Context(), opts)
		if err != nil {
			return err
		}
		a.data, a.human, a.warnings = result, fmt.Sprintf("Added %s\n", result.Path), result.Warnings
		return nil
	})
	flags := cmd.Flags()
	flags.StringVarP(&target, "stream", "s", "", "Target stream (defaults to the current stream)")
	flags.StringVarP(&opts.Alias, "alias", "a", "", "Checkout directory name")
	flags.StringVarP(&opts.Branch, "branch", "b", "", "Worktree branch (defaults to the stream branch)")
	flags.StringVar(&opts.BaseBranch, "base-branch", "", "Starting ref for a new branch")
	flags.BoolVar(&enable, "submodules", false, "Initialize submodules")
	flags.BoolVar(&disable, "no-submodules", false, "Skip submodule initialization")
	flags.StringVar(&opts.Owner, "by", "", "Act as this lease owner")
	flags.BoolVar(&opts.Force, "force", false, "Add despite a conflicting lease")
	flags.BoolVar(&opts.NoFetch, "no-fetch", false, "Skip fetching origin")
	return cmd
}

func (a *application) listCmd() *cobra.Command {
	var owner string
	var idle, metadataOnly bool
	cmd := command("list", "List workstreams", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		list, err := m.List(cmd.Context(), owner, idle, metadataOnly)
		if err != nil {
			return err
		}
		if metadataOnly {
			rows := [][]string{{"STREAM", "REPOS", "OWNER", "PATH"}}
			info := make([]stream.StreamInfo, 0, len(list))
			for _, item := range list {
				info = append(info, item.StreamInfo)
				rows = append(rows, []string{item.Name, strconv.Itoa(item.RepoCount), item.Owner, item.Path})
			}
			a.data, a.human = info, output.Table(rows)
			return nil
		}
		rows := [][]string{{"STREAM", "REPOS", "OWNER", "STATUS", "PATH"}}
		for _, item := range list {
			state := "clean"
			if !item.Clean {
				state = "dirty"
			}
			activity := fmt.Sprintf("%d/%d active", item.ActiveRepos, item.RepoCount)
			rows = append(rows, []string{item.Name, activity, item.Owner, state, item.Path})
		}
		a.data, a.human = list, output.Table(rows)
		return nil
	})
	cmd.Flags().StringVar(&owner, "owner", "", "Filter by lease owner")
	cmd.Flags().BoolVar(&idle, "idle", false, "Show unleased streams")
	cmd.Flags().BoolVar(&metadataOnly, "metadata-only", false, "List workstream metadata without inspecting Git")
	return cmd
}

func (a *application) statusCmd() *cobra.Command {
	return command("status [<name>]", "Show live Git status and lease", cobra.MaximumNArgs(1), func(cmd *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		name, err := resolveTarget(m, first(args))
		if err != nil {
			return err
		}
		status, err := m.Status(cmd.Context(), name)
		if err != nil {
			return err
		}
		owner := "idle"
		if status.Lease != nil {
			owner = fmt.Sprintf("%s (since %s)", status.Lease.Owner, status.Lease.ClaimedAt)
			if status.Lease.Note != "" {
				owner += " " + status.Lease.Note
			}
		}
		rows := [][]string{{"REPO", "BRANCH", "AHEAD", "BEHIND", "DIRTY", "UNTRACKED", "SUBMODULES", "PATH"}}
		for _, repo := range status.Repos {
			rows = append(rows, []string{repo.Alias, repo.Branch, strconv.Itoa(repo.Ahead), strconv.Itoa(repo.Behind),
				strconv.Itoa(repo.Dirty), strconv.Itoa(repo.Untracked), repo.Submodule, repo.Path})
		}
		a.data, a.human = status, fmt.Sprintf("%s  %s\nLease: %s\n%s", status.Name, status.Path, owner, output.Table(rows))
		return nil
	})
}

func (a *application) claimCmd() *cobra.Command {
	var owner, note string
	var force bool
	cmd := command("claim <name>", "Acquire a stream lease", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		current, err := m.Claim(args[0], owner, note, force)
		if err != nil {
			return err
		}
		a.data = current
		a.human = fmt.Sprintf("Claimed %s as %s\n", args[0], current.Owner)
		return nil
	})
	cmd.Flags().StringVar(&owner, "by", "", "Lease owner (defaults to default_owner)")
	cmd.Flags().StringVar(&note, "note", "", "What the owner is working on")
	cmd.Flags().BoolVar(&force, "force", false, "Replace an existing lease")
	return cmd
}

func (a *application) releaseCmd() *cobra.Command {
	var owner string
	var force bool
	cmd := command("release [<name>]", "Release a stream lease", cobra.MaximumNArgs(1), func(_ *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		name, err := resolveTarget(m, first(args))
		if err != nil {
			return err
		}
		if err := m.Release(name, owner, force); err != nil {
			return err
		}
		a.data, a.human = map[string]string{"name": name}, fmt.Sprintf("Released %s\n", name)
		return nil
	})
	cmd.Flags().StringVar(&owner, "by", "", "Lease owner (defaults to default_owner)")
	cmd.Flags().BoolVar(&force, "force", false, "Release regardless of the owner")
	return cmd
}

func (a *application) removeCmd() *cobra.Command {
	var opts stream.RemoveOptions
	cmd := command("rm <name>", "Remove a stream and its worktrees", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		opts.Name = args[0]
		result, err := m.Remove(cmd.Context(), opts)
		if err != nil {
			return err
		}
		a.data, a.human = result, fmt.Sprintf("Removed %s\n", result.Path)
		if len(result.RetainedBranches) > 0 {
			a.human += "Retained unmerged branches: " + strings.Join(result.RetainedBranches, ", ") + "\n"
		}
		return nil
	})
	cmd.Flags().StringVar(&opts.Owner, "by", "", "Lease owner (defaults to default_owner)")
	cmd.Flags().BoolVar(&opts.Force, "force", false, "Remove despite a conflicting lease or dirty worktree")
	cmd.Flags().BoolVar(&opts.DeleteBranches, "delete-branches", false, "Delete merged branches created by Workstream")
	return cmd
}

func (a *application) pathCmd() *cobra.Command {
	var includeRepos bool
	cmd := command("path <name>", "Print the absolute path of a stream", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		if includeRepos {
			paths, err := m.Paths(args[0])
			if err != nil {
				return err
			}
			a.data, a.human = paths, strings.Join(append([]string{paths.Path}, paths.Repos...), "\n")+"\n"
			return nil
		}
		path, err := m.Path(args[0])
		if err != nil {
			return err
		}
		a.data, a.human = map[string]string{"path": path}, path+"\n"
		return nil
	})
	cmd.Flags().BoolVar(&includeRepos, "repos", false, "Include checkout paths from the stream manifest")
	return cmd
}

func (a *application) openCmd() *cobra.Command {
	var with string
	cmd := command("open [name]", "Open a stream in your editor", cobra.MaximumNArgs(1), func(cmd *cobra.Command, args []string) error {
		m, err := a.manager()
		if err != nil {
			return err
		}
		name, err := resolveTarget(m, first(args))
		if err != nil {
			return err
		}
		path, err := m.Path(name)
		if err != nil {
			return err
		}
		argv := editorCommand(with)
		if len(argv) == 0 {
			return apperr.New(apperr.Invalid, "no editor found; pass --with or set $VISUAL or $EDITOR")
		}
		child := exec.CommandContext(cmd.Context(), argv[0], append(argv[1:], path)...)
		child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, a.stderr
		if err := child.Run(); err != nil {
			return fmt.Errorf("open %s with %s: %w", name, argv[0], err)
		}
		a.data = map[string]any{"path": path, "command": argv}
		return nil
	})
	cmd.Flags().StringVar(&with, "with", "", "Editor command, such as code or zed (defaults to $WORKSTREAM_EDITOR, $VISUAL, then $EDITOR)")
	return cmd
}

// editorCommand picks the first configured editor, falling back to the OS file opener.
func editorCommand(with string) []string {
	for _, value := range []string{with, os.Getenv("WORKSTREAM_EDITOR"), os.Getenv("VISUAL"), os.Getenv("EDITOR")} {
		if fields := strings.Fields(value); len(fields) > 0 {
			return fields
		}
	}
	for _, opener := range []string{"open", "xdg-open"} {
		if path, err := exec.LookPath(opener); err == nil {
			return []string{path}
		}
	}
	return nil
}
