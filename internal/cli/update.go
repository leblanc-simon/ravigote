package cli

import (
	"time"

	"github.com/spf13/cobra"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/pipeline"
	"leblanc.io/ravigote/internal/state"
)

func (a *App) updateCommand() *cobra.Command {
	var opts runOptions
	var until string
	cmd := &cobra.Command{
		Use:                   i18n.T("update.use"),
		Short:                 i18n.T("update.short"),
		Long:                  i18n.T("update.long"),
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.update(cmd, args, opts, until)
		},
	}
	cmd.Flags().StringVar(&until, "until", "", i18n.T("update.flag_until"))
	opts.flags(cmd)
	return cmd
}

func (a *App) update(cmd *cobra.Command, names []string, opts runOptions, until string) error {
	if cmd.Flags().Changed("until") && !config.ValidUntil(until) {
		return i18n.E("config.invalid_until", until)
	}
	engine, projects, err := a.engine(cmd, names, opts)
	if err != nil || len(projects) == 0 {
		return err
	}
	for _, p := range projects {
		if until == config.UntilMerge || (until == "" && p.Until == config.UntilMerge) {
			a.warn(i18n.T("update.merge_unavailable", p.Name))
		}
	}
	results := engine.Update(cmd.Context(), projects, until, func(r pipeline.Result) {
		a.warn(i18n.T("run.progress", r.Project, r.Status.Label()))
		err := state.Update(a.Paths, func(entries map[string]state.Entry) {
			entries[r.Project] = state.Entry{Status: r.Status, Detail: r.Detail, URL: r.URL, Date: time.Now()}
		})
		if err != nil {
			a.warn(i18n.T("error.prefix", err))
		}
	})
	return a.report(cmd.Context(), results)
}
