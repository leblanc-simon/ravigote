package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/state"
)

func (a *App) removeCommand() *cobra.Command {
	return &cobra.Command{
		Use:                   i18n.T("remove.use"),
		Short:                 i18n.T("remove.short"),
		Long:                  i18n.T("remove.long"),
		DisableFlagsInUseLine: true,
		Args:                  atLeastOne("remove.name_required"),
		RunE:                  func(_ *cobra.Command, args []string) error { return a.remove(args) },
	}
}

func (a *App) remove(names []string) error {
	cfg, err := config.Load(a.Paths.Config())
	if err != nil {
		return err
	}
	for _, name := range names {
		if _, ok := cfg.Project(name); !ok {
			return i18n.E("selection.unknown", name)
		}
	}
	if !a.UI.Interactive() {
		return i18n.E("remove.interactive")
	}
	ok, err := a.UI.Confirm(i18n.T("remove.confirm", strings.Join(names, ", ")))
	if err != nil {
		return err
	}
	if !ok {
		a.say(i18n.T("remove.cancelled"))
		return nil
	}
	err = config.Edit(a.Paths, func(e *config.Editor) error {
		for _, name := range names {
			if err := e.RemoveProject(name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	err = state.Update(a.Paths, func(entries map[string]state.Entry) {
		for _, name := range names {
			delete(entries, name)
		}
	})
	if err != nil {
		return err
	}
	for _, name := range names {
		a.say(i18n.T("remove.done", name))
		if a.Paths.HasScript(name) {
			a.say(i18n.T("remove.script_kept", a.Paths.Script(name)))
		}
	}
	return nil
}
