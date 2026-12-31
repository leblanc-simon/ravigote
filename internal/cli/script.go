package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
	_, err = a.review(ctx, p, current, draft)
	return err
}

func (a *App) generate(ctx context.Context, cfg *config.Config, names []string, sel selection) error {
	// The review cannot be skipped, so there is no point in paying for a script
	// that nobody can accept.
	if !a.UI.Interactive() {
		return i18n.E("script.interactive")
	}
	projects, err := a.choose(cfg, names, sel)
	if err != nil || len(projects) == 0 {
		return err
	}
	if err := claude.Available(); err != nil {
		return err
	}
	redactor := secrets.NewRedactor(cfg.TokenEnvs())
	failed := false
	for _, p := range projects {
		if err := a.generateOne(ctx, cfg, p, redactor); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed = true
			a.warn(i18n.T("script.failed", p.Name, textx.Visible(redactor.Redact(err.Error()))))
		}
	}
	if failed {
		return errReported
	}
	return nil
}

func (a *App) generateOne(ctx context.Context, cfg *config.Config, p config.Project, redactor *secrets.Redactor) error {
	proposal, err := a.propose(ctx, cfg, p, redactor)
	if err != nil {
		return err
	}
	draft := script.Normalize(proposal.Script)
	if err := script.Check(ctx, draft); err != nil {
		return i18n.E("script.rejected", err, proposal.CostUSD)
	}
	current, err := script.Read(a.Paths.Script(p.Name))
	if err != nil {
		return err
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

	saved, err := a.review(ctx, p, current, draft)
	if err != nil || !saved || proposal.TestCommand == "" {
		return err
	}
	if textx.HasHidden(proposal.TestCommand) {
		return i18n.E("script.test_hidden_characters")
	}
	return config.Edit(a.Paths, func(e *config.Editor) error {
		filled, err := e.FillTest(p.Name, proposal.TestCommand)
		if filled {
			a.say(i18n.T("script.test_saved", p.Name))
		}
		return err
	})
}

// propose refreshes the clone and calls Claude in it.
func (a *App) propose(ctx context.Context, cfg *config.Config, p config.Project, redactor *secrets.Redactor) (claude.Proposal, error) {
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
		TokenNames: cfg.TokenEnvs(), Log: log,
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
// to write a script.
func (a *App) review(ctx context.Context, p config.Project, current, draft string) (bool, error) {
	for {
		problem := script.Check(ctx, draft)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		options := []ui.Option{
			{Label: i18n.T("script.accept"), Value: "accept"},
			{Label: i18n.T("script.edit"), Value: "edit"},
			{Label: i18n.T("script.abandon"), Value: "abandon"},
		}
		if problem != nil {
			a.warn(i18n.T("error.prefix", textx.Visible(problem.Error())))
			options = options[1:]
		} else if current != "" {
			diff, err := script.Diff(ctx, current, draft)
			if err != nil {
				return false, err
			}
			if diff == "" {
				a.say(i18n.T("script.unchanged"))
				return true, nil
			}
			a.say(i18n.T("script.diff", textx.Visible(diff)))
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
