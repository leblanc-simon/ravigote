// Package explorer lets the user walk through directories and check several
// Git repositories.
package explorer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/textx"
)

// Inspect tells why a repository cannot be checked, or returns an empty text.
type Inspect func(dir string) string

type entry struct {
	name   string
	path   string
	repo   bool
	reason string // why the repository cannot be checked
}

func (e entry) selectable() bool { return e.repo && e.reason == "" }

// loaded is the content of a directory, read in the background.
type loaded struct {
	dir     string
	focus   string // name to put the cursor on
	entries []entry
	err     error
}

// Model is the state of the explorer.
type Model struct {
	inspect Inspect
	dir     string
	entries []entry
	loading bool
	err     error

	cursor    int
	checked   []string // paths, in the order they were checked
	filter    string
	filtering bool
	hidden    bool // show the hidden directories
	hint      string

	width, height int

	done, aborted bool
}

// New returns an explorer opened on dir, with the cursor on focus if it exists.
func New(dir, focus string, inspect Inspect) (*Model, tea.Cmd) {
	m := &Model{inspect: inspect, width: 80, height: 24}
	return m, m.open(dir, focus)
}

// Start returns where to open the explorer: next to the repository that
// contains dir if there is one, in dir otherwise.
func Start(dir string) (open, focus string) {
	for current := dir; ; current = filepath.Dir(current) {
		if isRepository(current) {
			return filepath.Dir(current), filepath.Base(current)
		}
		if current == filepath.Dir(current) {
			return dir, ""
		}
	}
}

// Run shows the explorer and returns the checked paths. The second value is
// false if the user gave up.
func Run(dir string, inspect Inspect) ([]string, bool, error) {
	open, focus := Start(dir)
	model, first := New(open, focus, inspect)
	_, err := tea.NewProgram(starter{model, first}, tea.WithAltScreen()).Run()
	if err != nil {
		return nil, false, err
	}
	return model.Checked(), model.done, nil
}

// starter gives its first command to the model.
type starter struct {
	*Model
	first tea.Cmd
}

func (s starter) Init() tea.Cmd { return s.first }

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return nil }

// Checked returns the checked paths.
func (m *Model) Checked() []string { return slices.Clone(m.checked) }

func isRepository(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && info.IsDir()
}

func (m *Model) open(dir, focus string) tea.Cmd {
	m.dir, m.loading, m.err = dir, true, nil
	m.entries, m.cursor, m.filter, m.filtering = nil, 0, "", false
	inspect := m.inspect
	return func() tea.Msg {
		entries, err := read(dir, inspect)
		return loaded{dir: dir, focus: focus, entries: entries, err: err}
	}
}

func read(dir string, inspect Inspect) ([]entry, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var entries []entry
	for _, file := range files {
		path := filepath.Join(dir, file.Name())
		if !file.IsDir() {
			if file.Type()&os.ModeSymlink == 0 {
				continue
			}
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				continue
			}
		}
		if file.Name() != ".git" {
			entries = append(entries, entry{name: file.Name(), path: path})
		}
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range entries {
		if entries[i].repo = isRepository(entries[i].path); !entries[i].repo {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			entries[i].reason = inspect(entries[i].path)
			<-slots
		}()
	}
	wg.Wait()
	return entries, nil
}

// visible returns the entries that match the filter.
func (m *Model) visible() []entry {
	var out []entry
	for _, e := range m.entries {
		if strings.HasPrefix(e.name, ".") && !m.hidden {
			continue
		}
		if strings.Contains(strings.ToLower(e.name), strings.ToLower(m.filter)) {
			out = append(out, e)
		}
	}
	return out
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case loaded:
		if msg.dir != m.dir || !m.loading {
			return m, nil // the user has already moved on
		}
		m.loading, m.entries, m.err = false, msg.entries, msg.err
		if strings.HasPrefix(msg.focus, ".") {
			m.hidden = true
		}
		m.cursor = max(0, slices.IndexFunc(m.visible(), func(e entry) bool { return e.name == msg.focus }))
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *Model) key(msg tea.KeyMsg) tea.Cmd {
	m.hint = ""
	if msg.Type == tea.KeyCtrlC {
		m.aborted = true
		return tea.Quit
	}
	if m.filtering {
		switch msg.Type {
		case tea.KeyEsc:
			m.filter, m.filtering, m.cursor = "", false, 0
			return nil
		case tea.KeyEnter:
			m.filtering = false
			return nil
		case tea.KeyBackspace:
			if runes := []rune(m.filter); len(runes) > 0 {
				m.filter, m.cursor = string(runes[:len(runes)-1]), 0
			}
			return nil
		case tea.KeyRunes, tea.KeySpace:
			m.filter, m.cursor = m.filter+string(msg.Runes), 0
			return nil
		}
	}
	entries := m.visible()
	switch msg.String() {
	case "up", "k":
		m.cursor--
	case "down", "j":
		m.cursor++
	case "pgup":
		m.cursor -= m.rows()
	case "pgdown":
		m.cursor += m.rows()
	case "home":
		m.cursor = 0
	case "end":
		m.cursor = len(entries)
	case "right", "l":
		if m.cursor < len(entries) {
			return m.open(entries[m.cursor].path, "")
		}
	case "left", "h", "backspace":
		if parent := filepath.Dir(m.dir); parent != m.dir {
			return m.open(parent, filepath.Base(m.dir))
		}
	case " ":
		if m.cursor < len(entries) {
			m.toggle(entries[m.cursor])
		}
	case "a":
		m.toggleAll(entries)
	case "/":
		m.filtering = true
	case ".":
		m.hidden, m.cursor = !m.hidden, 0
	case "enter":
		if len(m.checked) == 0 {
			m.hint = i18n.T("explorer.nothing_checked")
			return nil
		}
		m.done = true
		return tea.Quit
	case "esc":
		if m.filter != "" {
			m.filter, m.cursor = "", 0
			return nil
		}
		m.aborted = true
		return tea.Quit
	case "q":
		m.aborted = true
		return tea.Quit
	}
	m.cursor = max(0, min(m.cursor, len(m.visible())-1))
	return nil
}

func (m *Model) toggle(e entry) {
	switch {
	case !e.repo:
		m.hint = i18n.T("explorer.not_a_repository")
	case e.reason != "":
		m.hint = e.reason
	default:
		if i := slices.Index(m.checked, e.path); i >= 0 {
			m.checked = slices.Delete(m.checked, i, i+1)
		} else {
			m.checked = append(m.checked, e.path)
		}
	}
}

// toggleAll checks every repository shown, or unchecks them if they all are.
func (m *Model) toggleAll(entries []entry) {
	var paths []string
	missing := false
	for _, e := range entries {
		if e.selectable() {
			paths = append(paths, e.path)
			missing = missing || !slices.Contains(m.checked, e.path)
		}
	}
	m.checked = slices.DeleteFunc(m.checked, func(path string) bool { return slices.Contains(paths, path) })
	if missing {
		m.checked = append(m.checked, paths...)
	}
}

// rows is the number of entries that fit on the screen.
func (m *Model) rows() int { return max(3, m.height-7) }

var (
	bold  = lipgloss.NewStyle().Bold(true)
	faint = lipgloss.NewStyle().Faint(true)
	green = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
)

// View implements tea.Model.
func (m *Model) View() string {
	if m.done || m.aborted {
		return ""
	}
	lines := []string{bold.Render(i18n.T("explorer.title")), textx.Visible(m.dir)}
	switch {
	case m.filtering:
		lines = append(lines, i18n.T("explorer.filter", m.filter+"▏"))
	case m.filter != "":
		lines = append(lines, i18n.T("explorer.filter", m.filter))
	default:
		lines = append(lines, "")
	}

	entries := m.visible()
	switch {
	case m.loading:
		lines = append(lines, faint.Render(i18n.T("explorer.loading")))
	case m.err != nil:
		lines = append(lines, i18n.T("explorer.unreadable", textx.Visible(m.err.Error())))
	case len(entries) == 0:
		lines = append(lines, faint.Render(i18n.T("explorer.empty")))
	}
	first := max(0, min(m.cursor-m.rows()/2, len(entries)-m.rows()))
	for i := first; i < min(len(entries), first+m.rows()); i++ {
		lines = append(lines, m.line(entries[i], i == m.cursor))
	}

	status := i18n.T("explorer.count", len(m.checked))
	if m.hint != "" {
		status = m.hint
	}
	lines = append(lines, "", bold.Render(status), faint.Render(i18n.T("explorer.help")), faint.Render(i18n.T("explorer.help_more")))
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], m.width, "…")
	}
	return strings.Join(lines, "\n")
}

func (m *Model) line(e entry, current bool) string {
	pointer := "  "
	if current {
		pointer = "> "
	}
	name := textx.Visible(e.name)
	switch {
	case !e.repo:
		name = "    " + name + "/"
		if inside := m.inside(e.path); inside > 0 {
			name += " " + green.Render(i18n.T("explorer.inside", inside))
		}
	case e.reason != "":
		return pointer + faint.Render(" -  "+name+" · "+e.reason)
	case slices.Contains(m.checked, e.path):
		name = green.Render("[x] " + name)
	default:
		name = "[ ] " + name
	}
	if current {
		name = bold.Render(name)
	}
	return pointer + name
}

// inside counts the checked repositories below a directory.
func (m *Model) inside(dir string) int {
	count := 0
	for _, path := range m.checked {
		if strings.HasPrefix(path, dir+string(filepath.Separator)) {
			count++
		}
	}
	return count
}
