// Package ui asks questions in the terminal.
package ui

import (
	"errors"
	"os"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/mattn/go-isatty"

	"leblanc.io/ravigote/internal/explorer"
	"leblanc.io/ravigote/internal/i18n"
)

// ErrAborted is returned when the user gives up instead of answering.
var ErrAborted = i18n.E("prompt.aborted")

// Option is a possible answer.
type Option struct {
	Label   string
	Value   string
	Checked bool // initial state in a MultiSelect
}

// Prompter asks questions to the user.
type Prompter interface {
	// Interactive reports whether questions can be asked.
	Interactive() bool
	// MultiSelect returns the values of the checked options.
	MultiSelect(title string, options []Option) ([]string, error)
	// Select returns the value of the chosen option.
	Select(title string, options []Option) (string, error)
	// Browse opens a directory explorer on dir and returns the repositories
	// checked. inspect tells why a repository cannot be checked, if so.
	Browse(dir string, inspect func(string) string) ([]string, error)
	// Text asks for a free text, empty if the user gives up.
	Text(title string) (string, error)
	// Confirm asks a yes or no question; the default answer is no.
	Confirm(title string) (bool, error)
}

// Terminal is the Prompter of the real terminal.
type Terminal struct{}

// Interactive implements Prompter.
func (Terminal) Interactive() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) && isatty.IsTerminal(os.Stdout.Fd())
}

// MultiSelect implements Prompter.
func (Terminal) MultiSelect(title string, options []Option) ([]string, error) {
	var values []string
	field := huh.NewMultiSelect[string]().Title(title).Options(convert(options)...).Value(&values)
	return values, run(field)
}

// Select implements Prompter.
func (Terminal) Select(title string, options []Option) (string, error) {
	var value string
	field := huh.NewSelect[string]().Title(title).Options(convert(options)...).Value(&value)
	return value, run(field)
}

// Browse implements Prompter.
func (Terminal) Browse(dir string, inspect func(string) string) ([]string, error) {
	paths, confirmed, err := explorer.Run(dir, inspect)
	if err == nil && !confirmed {
		err = ErrAborted
	}
	return paths, err
}

// Text implements Prompter.
func (Terminal) Text(title string) (string, error) {
	var value string
	err := form(huh.NewText().Title(title).Lines(4).CharLimit(4000).ExternalEditor(false).Value(&value)).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return "", nil
	}
	return strings.TrimSpace(value), err
}

// Confirm implements Prompter.
func (Terminal) Confirm(title string) (bool, error) {
	var value bool
	field := huh.NewConfirm().Title(title).Affirmative(i18n.T("prompt.yes")).Negative(i18n.T("prompt.no")).Value(&value)
	return value, run(field)
}

func convert(options []Option) []huh.Option[string] {
	out := make([]huh.Option[string], len(options))
	for i, option := range options {
		out[i] = huh.NewOption(option.Label, option.Value).Selected(option.Checked)
	}
	return out
}

func run(field huh.Field) error {
	err := form(field).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return ErrAborted
	}
	return err
}

func form(field huh.Field) *huh.Form {
	return huh.NewForm(huh.NewGroup(field)).WithKeyMap(keyMap())
}

func keyMap() *huh.KeyMap {
	keys := huh.NewDefaultKeyMap()
	up, down, filter := i18n.T("prompt.up"), i18n.T("prompt.down"), i18n.T("prompt.filter")
	submit := i18n.T("prompt.submit")

	keys.MultiSelect.Up.SetHelp("↑", up)
	keys.MultiSelect.Down.SetHelp("↓", down)
	keys.MultiSelect.Toggle.SetHelp("espace", i18n.T("prompt.toggle"))
	keys.MultiSelect.Filter.SetHelp("/", filter)
	keys.MultiSelect.SetFilter.SetHelp("échap", i18n.T("prompt.set_filter"))
	keys.MultiSelect.ClearFilter.SetHelp("échap", i18n.T("prompt.clear_filter"))
	keys.MultiSelect.SelectAll.SetHelp("ctrl+a", i18n.T("prompt.select_all"))
	keys.MultiSelect.SelectNone.SetHelp("ctrl+a", i18n.T("prompt.select_none"))
	keys.MultiSelect.Next.SetHelp("entrée", submit)
	keys.MultiSelect.Submit.SetHelp("entrée", submit)

	keys.Select.Up.SetHelp("↑", up)
	keys.Select.Down.SetHelp("↓", down)
	keys.Select.Filter.SetHelp("/", filter)
	keys.Select.SetFilter.SetHelp("échap", i18n.T("prompt.set_filter"))
	keys.Select.ClearFilter.SetHelp("échap", i18n.T("prompt.clear_filter"))
	keys.Select.Next.SetHelp("entrée", submit)
	keys.Select.Submit.SetHelp("entrée", submit)

	keys.Text.NewLine.SetHelp("alt+entrée", i18n.T("prompt.new_line"))
	keys.Text.Next.SetHelp("entrée", submit)
	keys.Text.Submit.SetHelp("entrée", submit)

	keys.Confirm.Toggle.SetHelp("←/→", i18n.T("prompt.switch"))
	keys.Confirm.Next.SetHelp("entrée", submit)
	keys.Confirm.Submit.SetHelp("entrée", submit)
	keys.Confirm.Accept.SetKeys("o", "O", "y")
	keys.Confirm.Accept.SetHelp("o", i18n.T("prompt.yes"))
	keys.Confirm.Reject.SetHelp("n", i18n.T("prompt.no"))
	return keys
}
