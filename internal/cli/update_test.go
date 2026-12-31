package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"leblanc.io/ravigote/internal/config"
)

// fakeForge simulates the merge requests of GitLab and GitHub.
type fakeForge struct {
	mu      sync.Mutex
	created []map[string]string
	paths   []string
	broken  bool
}

func (f *fakeForge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.URL.EscapedPath())
	if r.Header.Get("Authorization") != "Bearer jeton-secret" {
		http.Error(w, `{"message":"401"}`, http.StatusUnauthorized)
		return
	}
	if f.broken {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"jeton-secret insuffisant"}`)
		return
	}
	mr := func(i int) map[string]any {
		link := fmt.Sprintf("https://forge.test/mr/%d", i+1)
		return map[string]any{"iid": i + 1, "web_url": link, "source_project_id": 1, "target_project_id": 1,
			"number": i + 1, "html_url": link, "head": map[string]string{"ref": "ravigote/deps"}}
	}
	if r.Method == http.MethodPost {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["path"] = r.URL.EscapedPath()
		f.created = append(f.created, body)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(mr(len(f.created) - 1))
		return
	}
	found := []any{}
	for i, body := range f.created {
		if body["path"] == r.URL.EscapedPath() {
			found = append(found, mr(i))
		}
	}
	_ = json.NewEncoder(w).Encode(found)
}

func (e *env) forge(kind string) *fakeForge {
	e.t.Helper()
	fake := &fakeForge{}
	server := httptest.NewServer(fake)
	e.t.Cleanup(server.Close)
	e.t.Setenv("GITLAB_TOKEN", "jeton-secret")
	err := config.Edit(e.paths, func(ed *config.Editor) error {
		return ed.AddForge("gitlab.test", config.Forge{Type: kind, TokenEnv: "GITLAB_TOKEN", API: server.URL})
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return fake
}

const bump = "echo v2 > deps.lock; echo x > nouveau"

func (e *env) branch(bare string) string {
	return e.git(bare, "for-each-ref", "--format=%(objectname)", "refs/heads/ravigote/deps")
}

func TestUpdateUpToDate(t *testing.T) {
	e := newEnv(t)
	fake := e.forge("gitlab")
	bare, _ := e.project("un", "true", "true")
	e.mustRun("update", "un")
	if !strings.Contains(e.out.String(), "à jour") || e.branch(bare) != "" || len(fake.created) != 0 {
		t.Errorf("out:\n%s", &e.out)
	}
}

func TestUpdateOpensThenReusesMR(t *testing.T) {
	for kind, path := range map[string]string{"gitlab": "/projects/g%2Fun/merge_requests", "github": "/repos/g/un/pulls"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			fake := e.forge(kind)
			bare, work := e.project("un", bump, "grep v2 deps.lock")
			e.mustRun("update", "un")
			first := e.branch(bare)
			message := e.git(bare, "log", "-1", "--format=%B", "ravigote/deps")
			if message != "chore(deps): mise à jour des dépendances\n\nRavigote: minor" {
				t.Errorf("message = %q", message)
			}
			if files := e.git(bare, "diff", "--name-only", "main", "ravigote/deps"); files != "deps.lock" {
				t.Errorf("files = %q", files)
			}
			if len(fake.created) != 1 || fake.created[0]["path"] != path {
				t.Fatalf("created = %v", fake.created)
			}
			description := fake.created[0]["description"] + fake.created[0]["body"]
			for _, want := range []string{"minor", "`deps.lock`", "`grep v2 deps.lock`"} {
				if !strings.Contains(description, want) {
					t.Errorf("missing %q in %q", want, description)
				}
			}
			if !strings.Contains(e.out.String(), "https://forge.test/mr/1") {
				t.Errorf("out:\n%s", &e.out)
			}

			e.mustRun("update", "un")
			if len(fake.created) != 1 || e.branch(bare) != first {
				t.Error("second run should change nothing")
			}

			// The target moves on: the branch is rebuilt on top of it.
			e.write(work+"/autre", "x")
			e.git(work, "add", "autre")
			e.git(work, "commit", "-q", "-m", "autre")
			e.git(work, "push", "-q", "origin", "main")
			e.mustRun("update", "un")
			if e.git(bare, "rev-parse", "ravigote/deps^") != e.git(bare, "rev-parse", "main") || len(fake.created) != 1 {
				t.Error("branch not rebuilt")
			}
			e.mustRun("list")
			if !strings.Contains(e.out.String(), "MR ouverte (") {
				t.Errorf("list:\n%s", &e.out)
			}
		})
	}
}

func TestUpdateTestsFail(t *testing.T) {
	e := newEnv(t)
	fake := e.forge("gitlab")
	bare, _ := e.project("un", bump, "false")
	if e.run("update", "un") == 0 || !strings.Contains(e.out.String(), "échec des tests") {
		t.Errorf("out:\n%s", &e.out)
	}
	if e.branch(bare) != "" || len(fake.paths) != 0 {
		t.Error("something was pushed")
	}
}

func TestUpdateKeepsHumanCommit(t *testing.T) {
	e := newEnv(t)
	e.forge("gitlab")
	bare, work := e.project("un", bump, "true")
	e.mustRun("update", "un")
	e.git(work, "fetch", "-q")
	e.git(work, "checkout", "-q", "ravigote/deps")
	e.git(work, "commit", "-q", "--allow-empty", "-m", "à la main")
	e.git(work, "push", "-q", "origin", "ravigote/deps")
	human := e.branch(bare)
	if e.run("update", "un", "--major") == 0 || !strings.Contains(e.out.String(), human[:10]) {
		t.Errorf("out:\n%s", &e.out)
	}
	if e.branch(bare) != human {
		t.Error("human commit lost")
	}
}

func TestUpdateLeaseProtectsLateCommit(t *testing.T) {
	e := newEnv(t)
	e.forge("gitlab")
	bare, _ := e.project("un", bump, "true")
	e.mustRun("update", "un")
	// Someone pushes while the tests are running.
	other := e.git(bare, "rev-parse", "main")
	e.write(e.paths.Script("un"), "echo v3 > deps.lock; GIT_DIR='"+bare+"' git update-ref refs/heads/ravigote/deps "+other)
	if e.run("update", "un") == 0 || e.branch(bare) != other {
		t.Errorf("late commit overwritten:\n%s", &e.out)
	}
}

func TestUpdateOneFailureAmongThree(t *testing.T) {
	e := newEnv(t)
	fake := e.forge("gitlab")
	one, _ := e.project("un", bump, "true")
	e.project("deux", "exit 3", "true")
	three, _ := e.project("trois", bump, "true")
	if e.run("update", "--all") != 1 {
		t.Error("exit code should be 1")
	}
	if e.branch(one) == "" || e.branch(three) == "" || len(fake.created) != 2 {
		t.Errorf("the other projects should succeed:\n%s", &e.out)
	}
	if !strings.Contains(e.out.String(), "échec du script") {
		t.Errorf("out:\n%s", &e.out)
	}
}

func TestUpdateRequirements(t *testing.T) {
	e := newEnv(t)
	bare, _ := e.project("un", bump, "true")
	e.project("sans-script", "", "true")
	e.project("sans-test", bump, "")
	for name, want := range map[string]string{"un": "GITLAB_TOKEN", "sans-script": "pas de script", "sans-test": "commande de test"} {
		if e.run("update", name) == 0 || !strings.Contains(e.out.String(), want) {
			t.Errorf("%s:\n%s", name, &e.out)
		}
	}
	// No token is needed to stop at the branch.
	e.mustRun("update", "un", "--until", "branch")
	if e.branch(bare) == "" || !strings.Contains(e.out.String(), "branche poussée") {
		t.Errorf("out:\n%s", &e.out)
	}
}

func TestUpdateForgeErrorHidesToken(t *testing.T) {
	e := newEnv(t)
	fake := e.forge("gitlab")
	fake.broken = true
	e.project("un", bump, "true")
	if e.run("update", "un") == 0 || !strings.Contains(e.out.String(), "HTTP 403") {
		t.Errorf("out:\n%s", &e.out)
	}
	if strings.Contains(e.out.String()+e.err.String()+e.logs()+e.read(e.paths.State()), "jeton-secret") {
		t.Error("token shown")
	}
}

func TestUpdateNeverMergesYet(t *testing.T) {
	e := newEnv(t)
	fake := e.forge("gitlab")
	e.project("un", bump, "true", "--until", "merge")
	e.mustRun("update", "un", "--major")
	if !strings.Contains(e.err.String(), "pas encore disponible") || !strings.Contains(e.out.String(), "MR ouverte") {
		t.Errorf("out:\n%s%s", &e.err, &e.out)
	}
	for _, path := range fake.paths {
		if strings.HasPrefix(path, "PUT") {
			t.Errorf("unexpected call: %s", path)
		}
	}
}
