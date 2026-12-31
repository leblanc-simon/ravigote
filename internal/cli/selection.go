package cli

import (
	"slices"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/state"
	"leblanc.io/ravigote/internal/ui"

	"github.com/spf13/cobra"
)

type selection struct {
	tag string
	all bool
}

func (s *selection) flags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.tag, "tag", "", i18n.T("selection.flag_tag"))
	cmd.Flags().BoolVar(&s.all, "all", false, i18n.T("selection.flag_all"))
}

// asker lets the user check projects and returns their names.
type asker func(*config.Config) ([]string, error)

// choose returns the projects designated by the names or the flags, and asks
// the user otherwise. It never selects anything implicitly.
func (a *App) choose(cfg *config.Config, names []string, sel selection, ask asker) ([]config.Project, error) {
	given := 0
	for _, used := range []bool{len(names) > 0, sel.tag != "", sel.all} {
		if used {
			given++
		}
	}
	if given > 1 {
		return nil, i18n.E("selection.exclusive")
	}
	if len(cfg.Projects) == 0 {
		return nil, i18n.E("selection.no_project")
	}
	if given == 0 {
		var err error
		if names, err = ask(cfg); err != nil {
			return nil, err
		}
		if len(names) == 0 {
			a.say(i18n.T("selection.empty"))
			return nil, nil
		}
	}
	var out []config.Project
	for _, name := range names {
		p, ok := cfg.Project(name)
		if !ok {
			return nil, i18n.E("selection.unknown", name)
		}
		if !slices.ContainsFunc(out, func(q config.Project) bool { return q.Name == name }) {
			out = append(out, p)
		}
	}
	for _, p := range cfg.Projects {
		if sel.all || (sel.tag != "" && slices.Contains(p.Tags, sel.tag)) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, i18n.E("selection.no_match", sel.tag)
	}
	return out, nil
}

// askForScripts checks beforehand the projects that have no script. They come
// first: the list opens on the first checked option and hides those above it.
func (a *App) askForScripts(cfg *config.Config) ([]string, error) {
	var without, with []ui.Option
	for _, p := range cfg.Projects {
		if a.Paths.HasScript(p.Name) {
			with = append(with, ui.Option{Label: i18n.T("selection.with_script", p.Name), Value: p.Name})
		} else {
			without = append(without, ui.Option{Label: i18n.T("selection.without_script", p.Name), Value: p.Name, Checked: true})
		}
	}
	return a.UI.MultiSelect(i18n.T("selection.script_title"), append(without, with...))
}

func (a *App) ask(cfg *config.Config) ([]string, error) {
	if !a.UI.Interactive() {
		return nil, i18n.E("selection.interactive")
	}
	entries, err := state.Load(a.Paths)
	if err != nil {
		return nil, err
	}
	options := make([]ui.Option, len(cfg.Projects))
	for i, p := range cfg.Projects {
		last := i18n.T("selection.never")
		if entry, ok := entries[p.Name]; ok {
			last = entry.Summary()
		}
		options[i] = ui.Option{Label: i18n.T("selection.option", p.Name, last), Value: p.Name}
	}
	return a.UI.MultiSelect(i18n.T("selection.title"), options)
}
