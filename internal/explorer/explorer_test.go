package explorer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// session drives a model without a terminal.
type session struct {
	t *testing.T
	m *Model
}

func start(t *testing.T, dir, focus string) *session {
	m, cmd := New(dir, focus, func(path string) string {
		if filepath.Base(path) == "connu" {
			return "déjà ajouté"
		}
		return ""
	})
	m.Update(cmd())
	return &session{t, m}
}

var special = map[string]tea.KeyType{
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"enter": tea.KeyEnter, "esc": tea.KeyEsc, "end": tea.KeyEnd, "backspace": tea.KeyBackspace,
}

func (s *session) press(keys ...string) {
	for _, name := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
		if kind, ok := special[name]; ok {
			msg = tea.KeyMsg{Type: kind}
		} else if name == " " {
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
		}
		_, cmd := s.m.Update(msg)
		if cmd != nil && !s.m.done && !s.m.aborted {
			s.m.Update(cmd())
		}
	}
}

func (s *session) names() []string {
	var out []string
	for _, path := range s.m.Checked() {
		out = append(out, filepath.Base(path))
	}
	return out
}

func tree(t *testing.T) string {
	root := t.TempDir()
	for _, dir := range []string{"go/alpha/.git", "go/beta/.git", "go/connu/.git", "php/gamma/.git", "vide", ".cache"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "fichier"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCheckAcrossDirectories(t *testing.T) {
	s := start(t, tree(t), "")
	// go/ : alpha, then back and into php/ : gamma.
	s.press("right", " ", "left", "down", "right", " ", "enter")
	if !s.m.done || !slices.Equal(s.names(), []string{"alpha", "gamma"}) {
		t.Errorf("done = %v, checked = %v", s.m.done, s.names())
	}
}

func TestParentPutsCursorOnOrigin(t *testing.T) {
	root := tree(t)
	s := start(t, filepath.Join(root, "php"), "")
	s.press("left")
	if s.m.dir != root || s.m.visible()[s.m.cursor].name != "php" {
		t.Errorf("dir = %s, cursor = %d", s.m.dir, s.m.cursor)
	}
}

func TestWhatCannotBeChecked(t *testing.T) {
	root := tree(t)
	s := start(t, root, "")
	s.press(" ") // a plain directory
	if len(s.names()) != 0 || s.m.hint == "" {
		t.Error("plain directory checked")
	}
	s.press("enter")
	if s.m.done || s.m.hint == "" {
		t.Error("empty selection accepted")
	}
	s = start(t, filepath.Join(root, "go"), "connu")
	s.press(" ")
	if len(s.names()) != 0 || s.m.hint != "déjà ajouté" {
		t.Errorf("hint = %q, checked = %v", s.m.hint, s.names())
	}
	s.press("a")
	if !slices.Equal(s.names(), []string{"alpha", "beta"}) {
		t.Errorf("checked = %v", s.names())
	}
	s.press("a")
	if len(s.names()) != 0 {
		t.Errorf("checked = %v", s.names())
	}
}

func TestFilterAndHidden(t *testing.T) {
	root := tree(t)
	s := start(t, filepath.Join(root, "go"), "")
	s.press("/", "b", "e", "enter", " ", "esc")
	if !slices.Equal(s.names(), []string{"beta"}) || s.m.filter != "" || s.m.aborted {
		t.Errorf("checked = %v, filter = %q", s.names(), s.m.filter)
	}
	s = start(t, root, "")
	if view := s.m.View(); strings.Contains(view, ".cache") || strings.Contains(view, "fichier") {
		t.Errorf("view:\n%s", view)
	}
	s.press(".")
	if !strings.Contains(s.m.View(), ".cache") {
		t.Error("hidden directory not shown")
	}
}

func TestSmallScreenKeepsCursorVisible(t *testing.T) {
	root := t.TempDir()
	for i := range 50 {
		if err := os.Mkdir(filepath.Join(root, string(rune('a'+i/26))+string(rune('a'+i%26))), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := start(t, root, "")
	s.m.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	s.press("end")
	view := s.m.View()
	if !strings.Contains(view, "> ") || strings.Count(view, "\n")+1 > 12 {
		t.Errorf("view:\n%s", view)
	}
}

func TestAbortAndStart(t *testing.T) {
	root := tree(t)
	s := start(t, root, "")
	s.press("esc")
	if !s.m.aborted || s.m.done {
		t.Error("not aborted")
	}
	if open, focus := Start(filepath.Join(root, "go", "alpha", ".git")); open != filepath.Join(root, "go") || focus != "alpha" {
		t.Errorf("open = %s, focus = %s", open, focus)
	}
}
