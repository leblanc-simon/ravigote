package cli

import (
	"context"

	"github.com/spf13/cobra"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/pipeline"
	"leblanc.io/ravigote/internal/secrets"
)

type runOptions struct {
	selection
	major    bool
	parallel int
}

func (o *runOptions) flags(cmd *cobra.Command) {
	o.selection.flags(cmd)
	cmd.Flags().BoolVar(&o.major, "major", false, i18n.T("run.flag_major"))
	cmd.Flags().IntVar(&o.parallel, "parallel", 0, i18n.T("run.flag_parallel"))
}

func (a *App) checkCommand() *cobra.Command {
	var opts runOptions
	cmd := &cobra.Command{
		Use:                   "check [nom...]",
		Short:                 i18n.T("check.short"),
		Long:                  i18n.T("check.long"),
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.check(cmd, args, opts)
		},
	}
	opts.flags(cmd)
	return cmd
}

// engine selects the projects and prepares their execution.
func (a *App) engine(cmd *cobra.Command, names []string, opts runOptions) (*pipeline.Engine, []config.Project, error) {
	cfg, err := config.Load(a.Paths.Config())
	if err != nil {
		return nil, nil, err
	}
	parallel := cfg.Parallel
	if cmd.Flags().Changed("parallel") {
		if parallel = opts.parallel; parallel < 1 {
			return nil, nil, i18n.E("run.invalid_parallel")
		}
	}
	projects, err := a.choose(cfg, names, opts.selection, a.ask)
	if err != nil {
		return nil, nil, err
	}
	level := pipeline.Minor
	if opts.major {
		level = pipeline.Major
	}
	return &pipeline.Engine{
		Config: cfg, Paths: a.Paths, Level: level, Parallel: parallel, Pace: a.pace(),
		Redactor: secrets.NewRedactor(cfg.TokenEnvs()),
		Progress: func(project, step string) { a.warn(i18n.T("run.progress", project, step)) },
	}, projects, nil
}

func (a *App) check(cmd *cobra.Command, names []string, opts runOptions) error {
	engine, projects, err := a.engine(cmd, names, opts)
	if err != nil || len(projects) == 0 {
		return err
	}
	results := engine.Check(cmd.Context(), projects, func(r pipeline.Result) {
		if r.Diff != "" {
			a.say(i18n.T("check.diff", r.Project, r.Diff))
		}
	})
	return a.report(cmd.Context(), results)
}

// report prints the final table. The exit code is non-zero if a project failed.
func (a *App) report(ctx context.Context, results []pipeline.Result) error {
	rows := make([][]string, len(results))
	failed := false
	for i, r := range results {
		status := i18n.T("check.available")
		if r.Status != "" {
			status = r.Status.Label()
		}
		rows[i] = []string{r.Project, status, r.Detail, r.URL}
		failed = failed || !r.OK()
	}
	a.table([]string{
		i18n.T("table.project"), i18n.T("table.result"), i18n.T("table.detail"), i18n.T("table.link"),
	}, rows)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if failed {
		return errReported
	}
	return nil
}
