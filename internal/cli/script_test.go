package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"leblanc.io/ravigote/internal/ui"
)

// fakeClaude installs a claude binary that prints answer. It records its
// arguments and environment in home.
func (e *env) fakeClaude(answer string) {
	e.t.Helper()
	bin := filepath.Join(e.home, "bin")
	e.write(filepath.Join(e.home, "answer.json"), answer)
	e.write(filepath.Join(bin, "claude"), "#!/bin/bash\nprintf '%s\\n' \"$@\" > '"+e.home+"/claude.args'\n"+
		"env > '"+e.home+"/claude.env'\npwd > '"+e.home+"/claude.pwd'\ncat '"+e.home+"/answer.json'\n")
	if err := os.Chmod(filepath.Join(bin, "claude"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func answer(script, test string) string {
	data, _ := json.Marshal(map[string]any{
		"is_error": false, "total_cost_usd": 0.12,
		"structured_output": map[string]string{"script": script, "test_command": test, "notes": "mes notes"},
	})
	return string(data)
}

func (e *env) read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func scriptEnv(t *testing.T) *env {
	e := newEnv(t)
	_, work := e.remote("g/un", map[string]string{"a": "1"})
	e.mustRun("add", work)
	e.ui.interactive = true
	return e
}

func TestScriptAccepted(t *testing.T) {
	e := scriptEnv(t)
	t.Setenv("GITLAB_TOKEN", "jeton-secret")
	e.fakeClaude(answer("set -euo pipefail\necho ok", "make test"))
	e.ui.answers = []string{"accept"}
	e.mustRun("script", "un")
	for _, want := range []string{"echo ok", "make test", "mes notes", "0.12"} {
		if !strings.Contains(e.out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, &e.out)
		}
	}
	if got := e.read(e.paths.Script("un")); got != "set -euo pipefail\necho ok\n" {
		t.Errorf("script = %q", got)
	}
	if p, _ := e.config().Project("un"); p.Test != "make test" {
		t.Errorf("test = %q", p.Test)
	}
	args := e.read(filepath.Join(e.home, "claude.args"))
	for _, want := range []string{"--restricted", "--strict-mcp-config", "Read,Glob,Grep", "--permission-prompts\nnone", "--no-session-persistence"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing argument %q", want)
		}
	}
	if strings.Contains(e.read(filepath.Join(e.home, "claude.env")), "jeton-secret") {
		t.Error("token given to Claude")
	}
	if pwd := strings.TrimSpace(e.read(filepath.Join(e.home, "claude.pwd"))); pwd != e.paths.Clone("un") {
		t.Errorf("claude run in %s", pwd)
	}

	// A second script shows the diff, keeps the test command and can be refused.
	e.fakeClaude(answer("set -euo pipefail\necho autre", "autre test"))
	e.ui.answers = []string{"abandon"}
	e.mustRun("script", "un")
	if !strings.Contains(e.out.String(), "-echo ok\n+echo autre") {
		t.Errorf("no diff:\n%s", &e.out)
	}
	if !strings.Contains(e.read(e.paths.Script("un")), "echo ok") {
		t.Error("script replaced after a refusal")
	}
	e.ui.answers = []string{"accept"}
	e.mustRun("script", "un")
	if p, _ := e.config().Project("un"); p.Test != "make test" {
		t.Errorf("test command replaced by %q", p.Test)
	}
}

func TestScriptInvalidAnswers(t *testing.T) {
	cases := map[string]string{
		"not json":    "bonjour",
		"is_error":    `{"is_error":true,"result":"budget","structured_output":{"script":"echo","test_command":"","notes":""}}`,
		"no output":   `{"is_error":false,"result":"texte"}`,
		"no script":   `{"is_error":false,"structured_output":{"test_command":"","notes":""}}`,
		"wrong type":  `{"is_error":false,"structured_output":{"script":3,"test_command":"","notes":""}}`,
		"empty":       answer("  ", "make test"),
		"syntax":      answer("if then", "make test"),
		"escape code": answer("echo ok # \x1b[2K", "make test"),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			e := scriptEnv(t)
			e.fakeClaude(content)
			if e.run("script", "un") == 0 {
				t.Error("accepted")
			}
			if len(e.ui.titles) != 0 {
				t.Error("the user was asked to accept an invalid script")
			}
			if e.paths.HasScript("un") {
				t.Error("script saved")
			}
			if p, _ := e.config().Project("un"); p.Test != "" {
				t.Error("test command saved")
			}
		})
	}
}

func TestScriptNeedsTerminal(t *testing.T) {
	e := scriptEnv(t)
	e.fakeClaude(answer("echo ok", ""))
	e.ui.interactive = false
	if e.run("script", "un") == 0 || e.run("script") == 0 {
		t.Error("accepted without a terminal")
	}
	if e.read(filepath.Join(e.home, "claude.args")) != "" {
		t.Error("claude called")
	}
}

func TestScriptRefusedOption(t *testing.T) {
	e := scriptEnv(t)
	e.fakeClaude("")
	e.write(filepath.Join(e.home, "bin", "claude"), "#!/bin/bash\necho \"error: unknown option '--restricted'\" >&2\nexit 1\n")
	if e.run("script", "un") == 0 || !strings.Contains(e.err.String(), "l'option « --restricted » est refusée") {
		t.Errorf("err = %s", &e.err)
	}
}

func TestScriptEditAndShow(t *testing.T) {
	e := scriptEnv(t)
	if e.run("script", "un", "--show") == 0 {
		t.Error("--show without a script")
	}
	editor := filepath.Join(e.home, "editor.sh")
	e.write(editor, "cp \"$2\" '"+e.home+"/seen'\nprintf '%s\\n' \"$1\" > \"$2\"\n")
	t.Setenv("EDITOR", "sh "+editor+" 'echo manuel'")
	e.ui.answers = []string{"accept"}
	e.mustRun("script", "un", "--edit")
	if !strings.Contains(e.read(filepath.Join(e.home, "seen")), "MAJ_LEVEL") {
		t.Error("template not used")
	}
	e.mustRun("script", "un", "--show")
	if e.out.String() != "echo manuel\n" {
		t.Errorf("show = %q", &e.out)
	}
	// Invalid Bash cannot be accepted.
	t.Setenv("EDITOR", "sh "+editor+" 'if then'")
	e.ui.answers = []string{"accept"}
	e.run("script", "un", "--edit")
	if e.read(e.paths.Script("un")) != "echo manuel\n" {
		t.Error("invalid script saved")
	}
}

// fakeDiscussion makes claude give each answer in turn, and records the
// arguments of call n in claude.args.n.
func (e *env) fakeDiscussion(answers ...string) {
	e.t.Helper()
	e.fakeClaude("")
	for i, content := range answers {
		e.write(filepath.Join(e.home, "answer."+strconv.Itoa(i+1)), content)
	}
	e.write(filepath.Join(e.home, "bin", "claude"), "#!/bin/bash\ncd '"+e.home+"'\nn=$(( $(cat count 2>/dev/null || echo 0) + 1 ))\n"+
		"echo $n > count\nprintf '%s\\n' \"$@\" > claude.args.$n\ncat answer.$n\n")
}

func reply(text, script, test string) string {
	data, _ := json.Marshal(map[string]any{
		"is_error": false, "total_cost_usd": 0.10,
		"structured_output": map[string]string{"reply": text, "script": script, "test_command": test, "notes": ""},
	})
	return string(data)
}

func TestScriptDiscussion(t *testing.T) {
	e := scriptEnv(t)
	e.fakeDiscussion(
		answer("echo un", "make test"),
		reply("parce que", "echo un", "make test"),
		reply("c'est fait", "echo deux", "make check"),
	)
	e.ui.answers = []string{"discuss", "discuss", "discuss", "accept"}
	e.ui.messages = []string{"pourquoi ?", "", "mets deux"}
	e.mustRun("script", "un")
	out := e.out.String()
	for _, want := range []string{"Claude : parce que", "n'a pas changé", "Claude : c'est fait", "-echo un\n+echo deux", "make check", "0.32"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if got := e.read(e.paths.Script("un")); got != "echo deux\n" {
		t.Errorf("script = %q", got)
	}
	if p, _ := e.config().Project("un"); p.Test != "make check" {
		t.Errorf("test = %q", p.Test)
	}
	last := e.read(filepath.Join(e.home, "claude.args.3"))
	for _, want := range []string{"pourquoi ?", "parce que", "mets deux", "--restricted", "Read,Glob,Grep", "--no-session-persistence"} {
		if !strings.Contains(last, want) {
			t.Errorf("missing %q in the arguments", want)
		}
	}
}

func TestScriptDiscussionFailureKeepsDraft(t *testing.T) {
	for name, bad := range map[string]string{
		"syntax": reply("voilà", "if then", "x"), "no reply": answer("echo deux", "x"), "not json": "oups",
	} {
		t.Run(name, func(t *testing.T) {
			e := scriptEnv(t)
			e.fakeDiscussion(answer("echo un", "make test"), bad)
			e.ui.answers = []string{"discuss", "accept"}
			e.ui.messages = []string{"change"}
			e.mustRun("script", "un")
			if got := e.read(e.paths.Script("un")); got != "echo un\n" {
				t.Errorf("script = %q", got)
			}
			if p, _ := e.config().Project("un"); p.Test != "make test" {
				t.Errorf("test = %q", p.Test)
			}
		})
	}
}

// seriesEnv registers un, deux (which has a script) and trois.
func seriesEnv(t *testing.T) *env {
	e := scriptEnv(t)
	for _, name := range []string{"deux", "trois"} {
		_, work := e.remote("g/"+name, map[string]string{"a": "1"})
		e.mustRun("add", work)
	}
	e.write(e.paths.Script("deux"), "echo ancien\n")
	// Accept the default choice.
	e.ui.selected = func(options []ui.Option) []string {
		var checked []string
		if len(options) != 3 || options[2].Value != "deux" {
			e.t.Errorf("the project with a script should come last: %v", options)
		}
		for _, option := range options {
			if option.Checked {
				checked = append(checked, option.Value)
			}
		}
		return checked
	}
	return e
}

func TestScriptSeriesDefaultsToMissingScripts(t *testing.T) {
	e := seriesEnv(t)
	e.fakeDiscussion(answer("echo un", ""), answer("echo trois", ""))
	e.ui.answers = []string{"abandon", "accept"}
	e.mustRun("script")
	if e.paths.HasScript("un") || e.read(e.paths.Script("trois")) != "echo trois\n" || e.read(e.paths.Script("deux")) != "echo ancien\n" {
		t.Error("wrong scripts saved")
	}
	for _, want := range []string{"Projet 1 sur 2 : un", "Projet 2 sur 2 : trois", "Scripts enregistrés : trois", "Sans nouveau script : un"} {
		if !strings.Contains(e.out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, &e.out)
		}
	}
}

func TestScriptSeriesStops(t *testing.T) {
	for _, last := range []string{"stop", "ctrl+c"} {
		t.Run(last, func(t *testing.T) {
			e := seriesEnv(t)
			e.fakeDiscussion(answer("echo un", ""), answer("echo deux", ""), answer("echo trois", ""))
			e.ui.answers = []string{"accept", last}
			e.mustRun("script", "--all")
			if e.read(e.paths.Script("un")) != "echo un\n" || e.read(e.paths.Script("deux")) != "echo ancien\n" || e.paths.HasScript("trois") {
				t.Error("wrong scripts saved")
			}
			if e.read(filepath.Join(e.home, "count")) != "2\n" {
				t.Error("Claude called after the stop")
			}
			if !strings.Contains(e.out.String(), "Sans nouveau script : deux, trois") {
				t.Errorf("out:\n%s", &e.out)
			}
		})
	}
}

func TestScriptSeriesContinuesAfterFailure(t *testing.T) {
	e := seriesEnv(t)
	e.fakeDiscussion("oups", answer("echo trois", ""))
	e.ui.answers = []string{"accept"}
	if e.run("script") == 0 {
		t.Error("the failure should be reported")
	}
	if e.paths.HasScript("un") || !e.paths.HasScript("trois") {
		t.Error("wrong scripts saved")
	}
}
