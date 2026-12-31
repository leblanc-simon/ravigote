package cli

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/state"
)

func (a *App) listCommand() *cobra.Command {
	var tag string
	cmd := &cobra.Command{
		Use:                   "list [--tag x]",
		Short:                 i18n.T("list.short"),
		DisableFlagsInUseLine: true,
		Args:                  noArgs,
		RunE:                  func(*cobra.Command, []string) error { return a.list(tag) },
	}
	cmd.Flags().StringVar(&tag, "tag", "", i18n.T("list.flag_tag"))
	return cmd
}

func (a *App) list(tag string) error {
	cfg, err := config.Load(a.Paths.Config())
	if err != nil {
		return err
	}
	entries, err := state.Load(a.Paths)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, p := range cfg.Projects {
		if tag != "" && !slices.Contains(p.Tags, tag) {
			continue
		}
		script := i18n.T("list.script_no")
		if a.Paths.HasScript(p.Name) {
			script = i18n.T("list.script_yes")
		}
		result := i18n.T("format.none")
		if entry, ok := entries[p.Name]; ok {
			result = entry.Summary()
		}
		rows = append(rows, []string{p.Name, p.Target, p.Until, strings.Join(p.Tags, ", "), script, result})
	}
	if len(rows) == 0 {
		a.say(i18n.T("list.empty"))
		return nil
	}
	a.table([]string{
		i18n.T("table.project"), i18n.T("table.target"), i18n.T("table.until"),
		i18n.T("table.tags"), i18n.T("table.script"), i18n.T("table.last_result"),
	}, rows)
	return nil
}

func (a *App) table(header []string, rows [][]string) {
	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(header, "\t"))
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			if cell = strings.Join(strings.Fields(cell), " "); cell == "" {
				cell = i18n.T("format.none")
			}
			cells[i] = cell
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
	w.Flush()
}
