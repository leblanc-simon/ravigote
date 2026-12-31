// Package cli defines the commands of ravigote.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/pipeline"
	"leblanc.io/ravigote/internal/ui"
)

// App holds what the commands share.
type App struct {
	Paths config.Paths
	UI    ui.Prompter
	Out   io.Writer
	Err   io.Writer

	// Pace replaces the rhythm of the CI polling in the tests.
	Pace *pipeline.Pace

	mu sync.Mutex // keeps the messages of parallel projects apart
}

// Main runs the command line and returns the exit code.
func Main() int {
	paths, err := config.DefaultPaths()
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.T("error.prefix", err))
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app := &App{Paths: paths, UI: ui.Terminal{}, Out: os.Stdout, Err: os.Stderr}
	return app.Run(ctx, os.Args[1:])
}

// errReported makes the exit code non-zero when the reason is already shown.
var errReported = errors.New("reported")

// Run executes one command line and returns the exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	root := a.root()
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errReported):
	case errors.Is(err, context.Canceled):
		a.warn(i18n.T("error.interrupted"))
	default:
		a.warn(i18n.T("error.prefix", err))
	}
	return 1
}

func (a *App) say(text string)  { a.print(a.Out, text) }
func (a *App) warn(text string) { a.print(a.Err, text) }

func (a *App) pace() pipeline.Pace {
	if a.Pace != nil {
		return *a.Pace
	}
	return pipeline.DefaultPace
}

func (a *App) print(w io.Writer, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	fmt.Fprintln(w, text)
}

func (a *App) root() *cobra.Command {
	root := &cobra.Command{
		Use:           "ravigote",
		Short:         i18n.T("root.short"),
		Long:          i18n.T("root.long"),
		SilenceErrors: true,
		SilenceUsage:  true,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return i18n.E("error.unknown_command", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return flagError(err) })
	root.SetUsageTemplate(usageTemplate())
	root.AddCommand(a.addCommand(), a.listCommand(), a.removeCommand(), a.scriptCommand(), a.checkCommand(), a.updateCommand())
	for _, cmd := range append(root.Commands(), root) {
		cmd.Flags().BoolP("help", "h", false, i18n.T("help.flag"))
		cmd.Flags().SortFlags = false
	}
	root.SetHelpCommand(&cobra.Command{
		Use:   i18n.T("help.use"),
		Short: i18n.T("help.short"),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, _, err := cmd.Root().Find(args)
			if err != nil || (len(args) > 0 && target == cmd.Root()) {
				return i18n.E("error.unknown_command", args[0])
			}
			return target.Help()
		},
	})
	return root
}

// flagError translates the errors of the flag parser.
func flagError(err error) error {
	var unknown *pflag.NotExistError
	var missing *pflag.ValueRequiredError
	var invalid *pflag.InvalidValueError
	switch {
	case errors.As(err, &unknown):
		return i18n.E("error.unknown_flag", unknown.GetSpecifiedName())
	case errors.As(err, &missing):
		return i18n.E("error.flag_value_required", missing.GetSpecifiedName())
	case errors.As(err, &invalid):
		return i18n.E("error.flag_value_invalid", invalid.GetFlag().Name, invalid.GetValue())
	}
	return i18n.E("error.flag", err)
}

func atLeastOne(key string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) == 0 {
			return i18n.E(key)
		}
		return nil
	}
}

func noArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return i18n.E("error.unexpected_argument", args[0])
	}
	return nil
}

func usageTemplate() string {
	return i18n.T("help.usage") + `
{{if .HasAvailableSubCommands}}  {{.CommandPath}} ` + i18n.T("help.command_placeholder") + `{{else}}  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}

` + i18n.T("help.commands") + `{{range .Commands}}{{if .IsAvailableCommand}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

` + i18n.T("help.flags") + `
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}
`
}
