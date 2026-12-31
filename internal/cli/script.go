package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"leblanc.io/ravigote/internal/claude"
	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/runlog"
	"leblanc.io/ravigote/internal/script"
	"leblanc.io/ravigote/internal/secrets"
	"leblanc.io/ravigote/internal/textx"
	"leblanc.io/ravigote/internal/ui"
	"leblanc.io/ravigote/internal/workspace"
)

func (a *App) scriptCommand() *cobra.Command {
	var sel selection
	var show, edit bool
	cmd := &cobra.Command{
		Use:                   i18n.T("script.use"),
		Short:                 i18n.T("script.short"),
		Long:                  i18n.T("script.long"),
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(a.Paths.Config())
			if err != nil {
				return err
			}
			if !show && !edit {
				return a.generate(cmd.Context(), cfg, args, sel)
			}
			if show && edit {
				return i18n.E("script.show_or_edit")
			}
			if len(args) != 1 || sel.all || sel.tag != "" {
				return i18n.E("script.one_name")
			}
			project, ok := cfg.Project(args[0])
			if !ok {
				return i18n.E("selection.unknown", args[0])
			}
			if show {
				return a.showScript(project)
			}
			return a.editScript(cmd.Context(), project)
		},
	}
	cmd.Flags().BoolVar(&show, "show", false, i18n.T("script.flag_show"))
	cmd.Flags().BoolVar(&edit, "edit", false, i18n.T("script.flag_edit"))
	sel.flags(cmd)
	return cmd
}

func (a *App) showScript(p config.Project) error {
	content, err := script.Read(a.Paths.Script(p.Name))
	if err != nil {
		return err
	}
	if content == "" {
		return i18n.E("script.none", p.Name)
	}
	a.say(strings.TrimSuffix(textx.Visible(content), "\n"))
	return nil
}

func (a *App) editScript(ctx context.Context, p config.Project) error {
	if !a.UI.Interactive() {
		return i18n.E("script.interactive")
	}
	current, err := script.Read(a.Paths.Script(p.Name))
	if err != nil {
		return err
	}
	draft := current
	if draft == "" {
		draft = script.Template
	}
	if draft, err = a.openEditor(ctx, draft); err != nil {
		return err
	}
	if draft == current {
		a.say(i18n.T("script.unchanged"))
		return nil
	}
	_, err = a.review(ctx, p, current, draft, nil, 0)
	return err
}

func (a *App) generate(ctx context.Context, cfg *config.Config, names []string, sel selection) error {
	// The review cannot be skipped, so there is no point in paying for a script
	// that nobody can accept.
	if !a.UI.Interactive() {
		return i18n.E("script.interactive")
	}
	projects, err := a.choose(cfg, names, sel, a.askForScripts)
	if err != nil || len(projects) == 0 {
		return err
	}
	if err := claude.Available(); err != nil {
		return err
	}
	redactor := secrets.NewRedactor(cfg.TokenEnvs())
	var saved, unsaved []string
	failed := false
	for i, p := range projects {
		if len(projects) > 1 {
			a.say(i18n.T("script.progress", i+1, len(projects), p.Name))
		}
		remaining := len(projects) - i - 1
		ok, err := a.generateOne(ctx, cfg, p, redactor, remaining)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ok {
			saved = append(saved, p.Name)
		} else {
			unsaved = append(unsaved, p.Name)
		}
		// Ctrl+C in the menu gives up the series, not only this project.
		stopped := errors.Is(err, errStopped) || errors.Is(err, ui.ErrAborted)
		if err != nil && !stopped {
			failed = true
			a.warn(i18n.T("script.failed", p.Name, textx.Visible(redactor.Redact(err.Error()))))
		}
		if stopped {
			for _, left := range projects[i+1:] {
				unsaved = append(unsaved, left.Name)
			}
			break
		}
	}
	if len(projects) > 1 {
		if len(saved) > 0 {
			a.say(i18n.T("script.summary_saved", strings.Join(saved, ", ")))
		}
		if len(unsaved) > 0 {
			a.say(i18n.T("script.summary_unsaved", strings.Join(unsaved, ", ")))
		}
	}
	if failed {
		return errReported
	}
	return nil
}

// errStopped ends a series of scripts at the request of the user.
var errStopped = errors.New("stopped")

// generateOne reports whether the script was saved. remaining is the number of
// projects that follow.
func (a *App) generateOne(ctx context.Context, cfg *config.Config, p config.Project, redactor *secrets.Redactor, remaining int) (bool, error) {
	proposal, err := a.propose(ctx, cfg, p, redactor, nil)
	if err != nil {
		return false, err
	}
	draft := script.Normalize(proposal.Script)
	if err := script.Check(ctx, draft); err != nil {
		return false, i18n.E("script.rejected", err, proposal.CostUSD)
	}
	current, err := script.Read(a.Paths.Script(p.Name))
	if err != nil {
		return false, err
	}
	a.say(i18n.T("script.heading", p.Name))
	a.say(textx.Visible(draft))
	test := textx.Visible(proposal.TestCommand)
	if test == "" {
		test = i18n.T("format.none")
	}
	a.say(i18n.T("script.test_command", test))
	if p.Test != "" {
		a.say(i18n.T("script.test_kept", p.Test))
	}
	a.say(i18n.T("script.notes", textx.Visible(proposal.Notes)))
	a.say(i18n.T("script.cost", proposal.CostUSD))

	saved, err := a.review(ctx, p, current, draft, a.discussion(cfg, p, redactor, &proposal), remaining)
	if err != nil || !saved || proposal.TestCommand == "" {
		return saved, err
	}
	if textx.HasHidden(proposal.TestCommand) {
		return true, i18n.E("script.test_hidden_characters")
	}
	return true, config.Edit(a.Paths, func(e *config.Editor) error {
		filled, err := e.FillTest(p.Name, proposal.TestCommand)
		if filled {
			a.say(i18n.T("script.test_saved", p.Name))
		}
		return err
	})
}

// discuss sends a message about draft to Claude and returns the new draft.
type discuss func(ctx context.Context, draft, message string) (string, error)

// discussion lets the user talk with Claude about proposal, which follows the
// changes of the test command. A failed exchange changes nothing.
func (a *App) discussion(cfg *config.Config, p config.Project, redactor *secrets.Redactor, proposal *claude.Proposal) discuss {
	var exchanges []claude.Exchange
	total := proposal.CostUSD
	return func(ctx context.Context, draft, message string) (string, error) {
		answer, err := a.propose(ctx, cfg, p, redactor, &claude.Discussion{
			Exchanges: append(slices.Clone(exchanges), claude.Exchange{User: message}),
			Script:    draft, TestCommand: proposal.TestCommand,
		})
		if err != nil {
			return draft, err
		}
		total += answer.CostUSD
		updated := script.Normalize(answer.Script)
		if updated != draft {
			if err := script.Check(ctx, updated); err != nil {
				return draft, i18n.E("script.rejected", err, total)
			}
		}
		exchanges = append(exchanges, claude.Exchange{User: message, Claude: answer.Reply})
		a.say(i18n.T("script.reply", textx.Visible(answer.Reply)))
		if updated != draft {
			diff, err := script.Diff(ctx, draft, updated)
			if err != nil {
				return draft, err
			}
			a.say(i18n.T("script.revised", textx.Visible(diff)))
		} else {
			a.say(i18n.T("script.not_revised"))
		}
		if answer.TestCommand != proposal.TestCommand {
			a.say(i18n.T("script.test_command", textx.Visible(answer.TestCommand)))
			proposal.TestCommand = answer.TestCommand
		}
		a.say(i18n.T("script.total_cost", total))
		return updated, nil
	}
}

// propose refreshes the clone and calls Claude in it.
func (a *App) propose(ctx context.Context, cfg *config.Config, p config.Project, redactor *secrets.Redactor, talk *claude.Discussion) (claude.Proposal, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, time.Duration(cfg.Timeout), i18n.E("error.timeout", time.Duration(cfg.Timeout)))
	defer cancel()
	log, err := runlog.Create(a.Paths, p.Name, redactor)
	if err != nil {
		return claude.Proposal{}, err
	}
	defer log.Close()

	a.warn(i18n.T("script.cloning", p.Name))
	clone, err := workspace.Open(ctx, a.Paths, cfg.Branch, p, log)
	if err != nil {
		return claude.Proposal{}, cause(ctx, err)
	}
	defer clone.Close()
	a.warn(i18n.T("script.asking", p.Name))
	proposal, err := claude.Generate(ctx, claude.Request{
		Dir: clone.Dir, Model: cfg.Claude.Model, MaxBudgetUSD: cfg.Claude.MaxBudgetUSD,
		TokenNames: cfg.TokenEnvs(), Log: log, Discussion: talk,
	})
	return proposal, cause(ctx, err)
}

// cause replaces a bare context error with its reason.
func cause(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return context.Cause(ctx)
	}
	return err
}

// review asks the user to accept the script and saves it. It is the only way
// to write a script. talk is nil when Claude takes no part in it. remaining is
// the number of projects that follow in the series.
func (a *App) review(ctx context.Context, p config.Project, current, draft string, talk discuss, remaining int) (bool, error) {
	compared := ""
	for {
		problem := script.Check(ctx, draft)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		options := []ui.Option{
			{Label: i18n.T("script.accept"), Value: "accept"},
		}
		if talk != nil {
			options = append(options, ui.Option{Label: i18n.T("script.discuss"), Value: "discuss"})
		}
		options = append(options,
			ui.Option{Label: i18n.T("script.edit"), Value: "edit"})
		if remaining > 0 {
			options = append(options,
				ui.Option{Label: i18n.T("script.skip"), Value: "abandon"},
				ui.Option{Label: i18n.T("script.stop", remaining), Value: "stop"})
		} else {
			options = append(options, ui.Option{Label: i18n.T("script.abandon"), Value: "abandon"})
		}
		if problem != nil {
			a.warn(i18n.T("error.prefix", textx.Visible(problem.Error())))
			options = options[1:]
		} else if current != "" && draft != compared {
			compared = draft
			diff, err := script.Diff(ctx, current, draft)
			if err != nil {
				return false, err
			}
			if diff == "" {
				a.say(i18n.T("script.unchanged"))
				if talk == nil {
					return true, nil
				}
			} else {
				a.say(i18n.T("script.diff", textx.Visible(diff)))
			}
		}
		answer, err := a.UI.Select(i18n.T("script.question", p.Name), options)
		if err != nil {
			return false, err
		}
		switch {
		case answer == "accept" && problem == nil:
			if err := script.Save(a.Paths.Script(p.Name), draft); err != nil {
				return false, err
			}
			a.say(i18n.T("script.saved", a.Paths.Script(p.Name)))
			return true, nil
		case answer == "stop":
			return false, errStopped
		case answer == "discuss" && talk != nil:
			message, err := a.UI.Text(i18n.T("script.message"))
			if err != nil {
				return false, err
			}
			if message == "" {
				continue
			}
			updated, err := talk(ctx, draft, message)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if err != nil {
				a.warn(i18n.T("script.discussion_failed", textx.Visible(err.Error())))
			}
			draft = updated
		case answer == "edit":
			edited, err := a.openEditor(ctx, draft)
			if err != nil {
				return false, err
			}
			if edited != draft {
				a.say(textx.Visible(edited))
			}
			draft = edited
		default:
			a.say(i18n.T("script.abandoned"))
			return false, nil
		}
	}
}

// openEditor lets the user change content in $EDITOR.
func (a *App) openEditor(ctx context.Context, content string) (string, error) {
	editor := os.Getenv("EDITOR")
	if strings.TrimSpace(editor) == "" {
		return "", i18n.E("script.no_editor")
	}
	dir, err := os.MkdirTemp("", "ravigote-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "script.sh")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return "", err
	}
	// Like Git, accept options in the variable.
	cmd := exec.CommandContext(ctx, "sh", "-c", editor+` "$@"`, editor, path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", i18n.E("script.editor_failed", err)
	}
	data, err := os.ReadFile(path)
	return script.Normalize(string(data)), err
}
