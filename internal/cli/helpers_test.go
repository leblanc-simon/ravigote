package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/pipeline"
	"leblanc.io/ravigote/internal/ui"
)

// fakeUI answers the questions with prepared values.
type fakeUI struct {
	interactive bool
	selected    func([]ui.Option) []string
	answers     []string
	messages    []string
	browse      func(dir string, inspect func(string) string) []string
	confirm     bool
	titles      []string
}

func (f *fakeUI) Interactive() bool { return f.interactive }
func (f *fakeUI) MultiSelect(title string, options []ui.Option) ([]string, error) {
	f.titles = append(f.titles, title)
	return f.selected(options), nil
}
func (f *fakeUI) Select(title string, _ []ui.Option) (string, error) {
	f.titles = append(f.titles, title)
	answer := f.answers[0]
	f.answers = f.answers[1:]
	if answer == "ctrl+c" {
		return "", ui.ErrAborted
	}
	return answer, nil
}
func (f *fakeUI) Browse(dir string, inspect func(string) string) ([]string, error) {
	return f.browse(dir, inspect), nil
}
func (f *fakeUI) Text(string) (string, error) {
	message := f.messages[0]
	f.messages = f.messages[1:]
	return message, nil
}
func (f *fakeUI) Confirm(title string) (bool, error) {
	f.titles = append(f.titles, title)
	return f.confirm, nil
}

// env is an isolated installation. The remote git@gitlab.test:<slug>.git is
// rewritten by Git to a bare repository below remotes.
type env struct {
	t        *testing.T
	home     string
	remotes  string
	paths    config.Paths
	ui       *fakeUI
	pace     pipeline.Pace
	ctx      context.Context
	out, err bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	e := &env{t: t, home: home, remotes: filepath.Join(home, "remotes"), ui: &fakeUI{},
		ctx: context.Background(), pace: pipeline.Pace{Interval: 5 * time.Millisecond, Absent: 100 * time.Millisecond}}
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME",
		"GITHUB_TOKEN", "GH_TOKEN", "GITLAB_TOKEN"} {
		t.Setenv(name, "")
	}
	gitconfig := filepath.Join(home, ".gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", gitconfig)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	e.write(gitconfig, "[user]\n\tname = Test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n"+
		"[url \"file://"+e.remotes+"/\"]\n\tinsteadOf = git@gitlab.test:\n\tinsteadOf = git@github.test:\n"+
		"\tinsteadOf = https://gitlab.test/\n")
	var err error
	if e.paths, err = config.DefaultPaths(); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) write(path, content string) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) git(dir string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// remote creates the bare repository of slug and a user checkout of it.
func (e *env) remote(slug string, files map[string]string) (bare, work string) {
	e.t.Helper()
	bare = filepath.Join(e.remotes, slug+".git")
	work = filepath.Join(e.home, "work", slug)
	if err := os.MkdirAll(bare, 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.git(bare, "init", "-q", "--bare")
	if err := os.MkdirAll(work, 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.git(work, "init", "-q")
	for name, content := range files {
		e.write(filepath.Join(work, name), content)
	}
	e.git(work, "add", "-A")
	e.git(work, "commit", "-q", "-m", "init")
	e.git(work, "remote", "add", "origin", "git@gitlab.test:"+slug+".git")
	e.git(work, "push", "-q", "origin", "main")
	return bare, work
}

func (e *env) run(args ...string) int {
	e.t.Helper()
	e.out.Reset()
	e.err.Reset()
	app := &App{Paths: e.paths, UI: e.ui, Out: &e.out, Err: &e.err, Pace: &e.pace}
	return app.Run(e.ctx, args)
}

func (e *env) mustRun(args ...string) {
	e.t.Helper()
	if code := e.run(args...); code != 0 {
		e.t.Fatalf("%v: exit %d\n%s%s", args, code, &e.out, &e.err)
	}
}

func (e *env) config() *config.Config {
	e.t.Helper()
	cfg, err := config.Load(e.paths.Config())
	if err != nil {
		e.t.Fatal(err)
	}
	return cfg
}
