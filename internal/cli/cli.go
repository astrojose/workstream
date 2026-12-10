package cli

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/config"
	"github.com/astrojose/workstream/internal/gitx"
	"github.com/astrojose/workstream/internal/output"
	"github.com/astrojose/workstream/internal/stream"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// version is set for releases with
// -ldflags "-X github.com/astrojose/workstream/internal/cli.version=<version>".
var version = "dev"

type application struct {
	configPath string
	json       bool
	verbose    bool
	stderr     io.Writer
	data       any
	human      string
	warnings   []string
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	app := &application{stderr: stderr}
	root := app.root()
	root.SetArgs(args)
	cmd, err := root.ExecuteContextC(ctx)
	jsonMode := app.json
	if err != nil {
		// Cobra can stop parsing before it reaches a later --json flag.
		jsonMode = requestedJSON(root, args)
	}
	command := root.Name()
	if cmd != nil && cmd != root {
		command = strings.TrimPrefix(cmd.CommandPath(), root.Name()+" ")
	}
	if err != nil {
		failure := apperr.From(gitx.Failure(err))
		if jsonMode {
			if err := output.JSON(stdout, command, nil, failure); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		} else {
			fmt.Fprintln(stderr, failure.Message)
			if repos, ok := failure.Details.(map[string][]string); ok {
				fmt.Fprintln(stderr, "Affected repos:", strings.Join(repos["repos"], ", "))
			}
		}
		return failure.ExitCode()
	}
	if jsonMode {
		if err := output.JSON(stdout, command, app.data, nil); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else if _, err := fmt.Fprint(stdout, app.human); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !jsonMode {
		for _, warning := range app.warnings {
			fmt.Fprintln(stderr, "warning:", warning)
		}
	}
	return 0
}

func (a *application) root() *cobra.Command {
	root := &cobra.Command{
		Use: "workstream", Short: "Manage multi-repo Git workstreams",
		SilenceErrors: true, SilenceUsage: true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.PersistentFlags().BoolVar(&a.json, "json", false, "Emit a JSON envelope")
	root.PersistentFlags().StringVar(&a.configPath, "config", "", "Override the config file path")
	root.PersistentFlags().BoolVar(&a.verbose, "verbose", false, "Show Git diagnostics on stderr")
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return apperr.New(apperr.Invalid, "%v", err)
	})
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		a.showHelp(cmd)
	})
	root.Args = checked(cobra.NoArgs)
	root.Run = func(cmd *cobra.Command, _ []string) { a.showHelp(cmd) }
	root.AddCommand(a.initCmd(), a.baseCmd(), a.templateCmd(), a.newCmd(), a.addCmd(),
		a.listCmd(), a.statusCmd(), a.claimCmd(), a.releaseCmd(), a.removeCmd(), a.pathCmd(), a.openCmd(), a.versionCmd())
	return root
}

func (a *application) versionCmd() *cobra.Command {
	return command("version", "Print the Workstream version", cobra.NoArgs, func(*cobra.Command, []string) error {
		v := currentVersion()
		a.data, a.human = map[string]string{"version": v}, v+"\n"
		return nil
	})
}

// currentVersion falls back to module build info so `go install ...@vX` reports vX.
func currentVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

func (a *application) showHelp(cmd *cobra.Command) {
	a.human = cmd.UsageString()
	a.data = map[string]string{"usage": a.human}
}

func checked(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return apperr.New(apperr.Invalid, "%v", err)
		}
		return nil
	}
}

func command(use, short string, args cobra.PositionalArgs, run func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: checked(args), RunE: run}
}

func group(use, short string) *cobra.Command {
	return command(use, short, cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		return apperr.New(apperr.Invalid, "unknown subcommand %q for %s", args[0], use)
	})
}

func (a *application) git() gitx.Client {
	var git gitx.Client
	if a.verbose {
		git.Diagnostic = log.New(a.stderr, "", 0)
	}
	return git
}

func (a *application) manager() (stream.Manager, error) {
	path, err := config.Path(a.configPath)
	if err != nil {
		return stream.Manager{}, err
	}
	return stream.Open(path, a.git())
}

func resolveTarget(m stream.Manager, name string) (string, error) {
	if name != "" {
		return m.StreamName(name, "")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return m.StreamName("", cwd)
}

func first(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

func requestedJSON(root *cobra.Command, args []string) bool {
	// Values can look like flags. Collect the v1 commands' value-taking flags
	// so a value such as "--json" in a note cannot switch the output mode.
	long, short := map[string]bool{}, map[byte]bool{}
	add := func(flag *pflag.Flag) {
		if flag.NoOptDefVal != "" {
			return
		}
		long[flag.Name] = true
		if flag.Shorthand != "" {
			short[flag.Shorthand[0]] = true
		}
	}
	root.PersistentFlags().VisitAll(add)
	for _, cmd := range root.Commands() {
		cmd.LocalNonPersistentFlags().VisitAll(add)
		for _, child := range cmd.Commands() {
			child.LocalNonPersistentFlags().VisitAll(add)
		}
	}
	var enabled bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == "--json" {
			enabled = true
		} else if value, ok := strings.CutPrefix(arg, "--json="); ok {
			enabled, _ = strconv.ParseBool(value)
		} else if name, ok := strings.CutPrefix(arg, "--"); ok && long[name] {
			i++
		} else if len(arg) == 2 && arg[0] == '-' && short[arg[1]] {
			i++
		}
	}
	return enabled
}
