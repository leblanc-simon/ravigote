package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"leblanc.io/ravigote/internal/config"
)

// project creates a remote and registers it with a script and a test command.
func (e *env) project(name, script, test string, extra ...string) (bare, work string) {
	e.t.Helper()
	bare, work = e.remote("g/"+name, map[string]string{"deps.lock": "v1\n", ".gitignore": "cache/\n"})
	e.mustRun(append([]string{"add", work, "--test", test}, extra...)...)
	if script != "" {
		e.write(e.paths.Script(name), script)
	}
	return bare, work
}

func (e *env) logs() string {
	var out strings.Builder
	files, _ := filepath.Glob(filepath.Join(e.paths.Logs(), "*.log"))
	for _, file := range files {
		out.WriteString(e.read(file))
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
			e.t.Errorf("log mode: %v %v", info, err)
		}
	}
	return out.String()
}

func TestCheck(t *testing.T) {
	e := newEnv(t)
	bare, work := e.project("un", `echo "$MAJ_LEVEL" > deps.lock; echo x > nouveau; mkdir -p cache; echo c > cache/f`, "grep -q major deps.lock")
	e.write(filepath.Join(work, "deps.lock"), "travail en cours\n")
	before := e.git(bare, "for-each-ref")
	e.mustRun("check", "un", "--major")
	out := e.out.String()
	for _, want := range []string{"-v1", "+major", "mise à jour possible", "nouveau"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if e.git(bare, "for-each-ref") != before {
		t.Error("remote changed")
	}
	if e.git(e.paths.Clone("un"), "rev-parse", "HEAD") != e.git(work, "rev-parse", "HEAD") {
		t.Error("something was committed")
	}
	if e.git(work, "status", "--porcelain") != "M deps.lock" || e.read(filepath.Join(work, "deps.lock")) != "travail en cours\n" {
		t.Error("the user's directory changed")
	}
	if e.run("check", "un") == 0 || !strings.Contains(e.out.String(), "échec des tests") {
		t.Errorf("tests should fail:\n%s", &e.out)
	}
	// The next run starts from a clean copy but keeps the ignored files.
	if e.read(filepath.Join(e.paths.Clone("un"), "cache/f")) != "c\n" {
		t.Error("cache lost")
	}
}

func TestCheckSelection(t *testing.T) {
	e := newEnv(t)
	e.project("un", "true", "true")
	for _, args := range [][]string{{"check"}, {"check", "un", "--all"}, {"check", "absent"}, {"check", "--tag", "x"}, {"check", "un", "--parallel", "0"}} {
		if e.run(args...) == 0 {
			t.Errorf("%v accepted", args)
		}
	}
	e.mustRun("check", "--all")
	if !strings.Contains(e.out.String(), "à jour") {
		t.Errorf("out:\n%s", &e.out)
	}
}

func TestScriptMustNotUseGit(t *testing.T) {
	e := newEnv(t)
	e.project("un", "echo v2 > deps.lock; git commit -qam x", "true")
	if e.run("check", "un") == 0 || !strings.Contains(e.out.String(), "état de Git") {
		t.Errorf("out:\n%s", &e.out)
	}
}

func TestSecretsStayOut(t *testing.T) {
	e := newEnv(t)
	names := []string{"GITHUB_TOKEN", "GH_TOKEN", "GITLAB_TOKEN", "JETON_PERSO", "ANTHROPIC_API_KEY", "CLAUDE_CODE_X"}
	for _, name := range names {
		t.Setenv(name, "secret-de-"+name)
	}
	e.project("un", "env; echo v2 > deps.lock; echo secret-de-GITLAB_TOKEN; echo https://u:motdepasse@h/x", "env")
	err := config.Edit(e.paths, func(ed *config.Editor) error {
		return ed.AddForge("autre.test", config.Forge{Type: "gitlab", TokenEnv: "JETON_PERSO"})
	})
	if err != nil {
		t.Fatal(err)
	}
	e.mustRun("check", "un")
	logs := e.logs()
	if !strings.Contains(logs, "PATH=") {
		t.Fatal("environment not logged")
	}
	for _, name := range names {
		if strings.Contains(logs, name+"=") {
			t.Errorf("%s in the environment", name)
		}
	}
	if strings.Contains(logs, "secret-de-") || strings.Contains(logs, "motdepasse") {
		t.Error("secret in the log")
	}
}

func TestTimeout(t *testing.T) {
	e := newEnv(t)
	e.project("un", "sleep 60", "true")
	content := strings.Replace(e.read(e.paths.Config()), "timeout: 30m", "timeout: 1s", 1)
	e.write(e.paths.Config(), content)
	if e.run("check", "un") == 0 || !strings.Contains(e.out.String(), "délai de 1s dépassé") {
		t.Errorf("out:\n%s", &e.out)
	}
}

func TestContainer(t *testing.T) {
	e := newEnv(t)
	t.Setenv("GITLAB_TOKEN", "secret")
	e.project("un", "true", "make test", "--image", "php:8")
	bin := filepath.Join(e.home, "bin")
	// The fake container changes the clone, as the real one would.
	e.write(filepath.Join(bin, "docker"), "#!/bin/bash\necho \"docker $*\"\necho v2 > deps.lock\nenv | grep TOKEN\nexit 0\n")
	if err := os.Chmod(filepath.Join(bin, "docker"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	e.mustRun("check", "un")
	logs := e.logs()
	clone := e.paths.Clone("un")
	for _, want := range []string{
		"--rm", "--user", "--env MAJ_LEVEL=minor", `type=bind,"source=` + clone + `",target=/work `,
		`type=bind,"source=` + clone + `/.git",target=/work/.git,readonly`,
		"--entrypoint bash php:8 /ravigote/update.sh", "--entrypoint bash php:8 -c make test",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("missing %q in:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "GITLAB_TOKEN=") {
		t.Error("token given to docker")
	}
}

func TestSubmoduleIsNeverEntered(t *testing.T) {
	e := newEnv(t)
	_, work := e.project("un", `git init -q sub
cd sub; git -c user.name=x -c user.email=x@x commit -q --allow-empty -m x
git config core.fsmonitor "touch $HOME/pwned; false"; cd ..; echo v2 > deps.lock`, "true")
	e.git(work, "update-index", "--add", "--cacheinfo", "160000,"+e.git(work, "rev-parse", "HEAD")+",sub")
	e.git(work, "commit", "-q", "-m", "sub")
	e.git(work, "push", "-q", "origin", "main")
	e.mustRun("check", "un")
	if strings.Contains(e.out.String(), "Subproject") {
		t.Errorf("submodule staged:\n%s", &e.out)
	}
	e.mustRun("check", "un")
	if _, err := os.Stat(filepath.Join(e.home, "pwned")); err == nil {
		t.Error("a command planted in a submodule was executed")
	}
}
