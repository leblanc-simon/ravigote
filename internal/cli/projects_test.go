package cli

import (
	"os"
	"strings"
	"testing"

	"leblanc.io/ravigote/internal/ui"
)

func TestAddFromPathAndURL(t *testing.T) {
	e := newEnv(t)
	_, work := e.remote("groupe/sous/un", map[string]string{"a": "1"})
	e.remote("groupe/deux", map[string]string{"a": "1"})
	e.mustRun("add", work, "git@gitlab.test:groupe/deux.git", "--tag", "x", "--tag", "y", "--test", "make test")
	if !strings.Contains(e.out.String(), "gitlab.test") || !strings.Contains(e.out.String(), "GITLAB_TOKEN") {
		t.Errorf("forge not announced:\n%s", &e.out)
	}
	cfg := e.config()
	p, ok := cfg.Project("un")
	if !ok || p.URL != "git@gitlab.test:groupe/sous/un.git" || p.Target != "main" || p.Until != "mr" ||
		p.Test != "make test" || len(p.Tags) != 2 {
		t.Errorf("project = %+v", p)
	}
	if forge, ok := cfg.Forge("gitlab.test"); !ok || forge.Type != "gitlab" {
		t.Errorf("forge = %+v", forge)
	}
	if e.run("add", "--name", "autre", work) == 0 {
		t.Error("same repository added twice")
	}
	e.mustRun("list", "--tag", "x")
	if !strings.Contains(e.out.String(), "deux") {
		t.Errorf("list:\n%s", &e.out)
	}
}

func TestAddRemovesSecret(t *testing.T) {
	e := newEnv(t)
	e.remote("g/p", map[string]string{"a": "1"})
	e.mustRun("add", "https://oauth2:motdepasse@gitlab.test/g/p.git")
	data, _ := os.ReadFile(e.paths.Config())
	if strings.Contains(string(data)+e.out.String()+e.err.String(), "motdepasse") {
		t.Error("secret kept")
	}
}

func TestAddScan(t *testing.T) {
	e := newEnv(t)
	e.remote("g/un", map[string]string{"a": "1"})
	e.remote("g/deux", map[string]string{"a": "1"})
	if e.run("add", "--scan", e.home+"/work") == 0 {
		t.Error("scan accepted without a terminal")
	}
	e.ui.interactive = true
	e.ui.selected = func(options []ui.Option) []string {
		if len(options) != 2 {
			t.Errorf("options = %v", options)
		}
		return []string{options[1].Value}
	}
	e.mustRun("add", "--scan", e.home+"/work")
	if cfg := e.config(); len(cfg.Projects) != 1 || cfg.Projects[0].Name != "un" {
		t.Errorf("projects = %+v", cfg.Projects)
	}
}

func TestRemove(t *testing.T) {
	e := newEnv(t)
	_, work := e.remote("g/un", map[string]string{"a": "1"})
	e.mustRun("add", work)
	if e.run("remove", "un") == 0 {
		t.Error("removed without confirmation")
	}
	e.ui.interactive = true
	e.mustRun("remove", "un")
	if len(e.config().Projects) != 1 {
		t.Error("removed after a refusal")
	}
	e.ui.confirm = true
	e.mustRun("remove", "un")
	if len(e.config().Projects) != 0 {
		t.Error("not removed")
	}
}

func TestErrorsAreTranslated(t *testing.T) {
	e := newEnv(t)
	for _, args := range [][]string{{"nope"}, {"list", "--nope"}, {"list", "x"}, {"add", "--name"}, {"help", "nope"}} {
		if e.run(args...) == 0 || !strings.HasPrefix(e.err.String(), "Erreur") {
			t.Errorf("%v: %s", args, &e.err)
		}
		if strings.Contains(e.err.String(), "unknown") || strings.Contains(e.err.String(), "needed") {
			t.Errorf("%v: English message: %s", args, &e.err)
		}
	}
}

func TestAddExplorer(t *testing.T) {
	e := newEnv(t)
	_, known := e.remote("g/connu", map[string]string{"a": "1"})
	_, one := e.remote("g/un", map[string]string{"a": "1"})
	_, two := e.remote("g/deux", map[string]string{"a": "1"})
	_, broken := e.remote("g/casse", map[string]string{"a": "1"})
	e.mustRun("add", known)
	if e.run("add") == 0 {
		t.Error("explorer opened without a terminal")
	}
	e.ui.interactive = true
	e.ui.browse = func(_ string, inspect func(string) string) []string {
		if inspect(known) == "" || inspect(one) != "" || inspect(e.home) == "" {
			t.Errorf("inspect: %q %q %q", inspect(known), inspect(one), inspect(e.home))
		}
		return []string{one, broken, two}
	}
	if err := os.RemoveAll(e.remotes + "/g/casse.git"); err != nil {
		t.Fatal(err)
	}
	// The unreachable repository does not prevent the others from being added.
	if e.run("add", "--tag", "x") == 0 {
		t.Error("the failure should be reported")
	}
	cfg := e.config()
	if len(cfg.Projects) != 3 || cfg.Projects[1].Name != "un" || cfg.Projects[2].Name != "deux" || len(cfg.Projects[2].Tags) != 1 {
		t.Errorf("projects = %+v", cfg.Projects)
	}
	e.ui.browse = func(string, func(string) string) []string { return []string{one, two} }
	if e.run("add", "--name", "x") == 0 {
		t.Error("--name accepted for several projects")
	}
}
