package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `# mon commentaire
branch: ravigote/deps
forges:
  gitlab.example.com: {type: gitlab, token_env: GITLAB_TOKEN}
projects:
  # le premier
  - name: un
    url: git@gitlab.example.com:g/un.git
    target: main
`

func write(t *testing.T, content string) Paths {
	t.Helper()
	paths := Paths{ConfigDir: t.TempDir(), StateDir: t.TempDir()}
	if err := os.WriteFile(paths.Config(), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestLoadRejects(t *testing.T) {
	project := func(extra string) string { return sample + extra }
	cases := map[string]struct{ content, want string }{
		"unknown key":    {"inconnu: 1\n", "inconnu"},
		"duplicate name": {project("  - {name: un, url: 'git@h:a/b', target: main}\n"), "un"},
		"path as name":   {project("  - {name: ../x, url: 'git@h:a/b', target: main}\n"), "../x"},
		"target=branch":  {project("  - {name: x, url: 'git@h:a/b', target: ravigote/deps}\n"), "ravigote/deps"},
		"option target":  {project("  - {name: x, url: 'git@h:a/b', target: --all}\n"), "--all"},
		"secret in url":  {project("  - {name: x, url: 'https://u:motdepasse@h/a/b', target: main}\n"), "x"},
		"token pasted":   {"forges: {h: {type: github, token_env: ghp_motdepasse}}\n", "token_env"},
		"duration":       {"timeout: bientot\n", "bientot"},
	}
	for name, c := range cases {
		_, err := Load(write(t, c.content).Config())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "motdepasse") {
			t.Errorf("%s: secret in error: %v", name, err)
		}
	}
}

func TestEditKeepsComments(t *testing.T) {
	paths := write(t, sample)
	err := Edit(paths, func(e *Editor) error {
		return e.AddProject(Project{Name: "deux", URL: "git@gitlab.example.com:g/deux.git", Target: "main", Until: UntilMR})
	})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(paths.Config())
	for _, want := range []string{"# mon commentaire", "# le premier", "name: deux"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in:\n%s", want, data)
		}
	}
	info, _ := os.Stat(paths.Config())
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	if err := Edit(paths, func(e *Editor) error { return e.RemoveProject("un") }); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(paths.Config())
	if err != nil || len(cfg.Projects) != 1 || cfg.Projects[0].Name != "deux" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
}

func TestNewForgeNeverSharesToken(t *testing.T) {
	cfg := &Config{Forges: map[string]Forge{"gitlab.com": {Type: GitLab, TokenEnv: "GITLAB_TOKEN"}}}
	if got := cfg.NewForge("git.example.org").TokenEnv; got != "GITLAB_TOKEN_GIT_EXAMPLE_ORG" {
		t.Errorf("token_env = %s", got)
	}
}

func TestDefaultPathsXDG(t *testing.T) {
	t.Setenv("HOME", "/h")
	t.Setenv("XDG_CONFIG_HOME", "/c")
	t.Setenv("XDG_CACHE_HOME", "relatif")
	t.Setenv("XDG_STATE_HOME", "")
	p, err := DefaultPaths()
	if err != nil || p.Config() != "/c/ravigote/config.yaml" || p.Clone("x") != "/h/.cache/ravigote/repos/x" ||
		p.State() != filepath.Join("/h", ".local/state/ravigote/state.json") {
		t.Errorf("paths = %+v, err = %v", p, err)
	}
}
