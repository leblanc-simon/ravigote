package cli

import (
	"context"
	"strings"
	"testing"
	"time"
)

// mergeEnv registers a project in merge mode whose CI follows ci.
func mergeEnv(t *testing.T, kind string, ci func(int) string) (*env, *fakeForge) {
	e := newEnv(t)
	fake := e.forge(kind)
	fake.ci = ci
	fake.bare, _ = e.project("un", bump, "true", "--until", "merge")
	return e, fake
}

func always(state string) func(int) string { return func(int) string { return state } }

func eachForge(t *testing.T, test func(*testing.T, string)) {
	for _, kind := range []string{"gitlab", "github"} {
		t.Run(kind, func(t *testing.T) { test(t, kind) })
	}
}

func TestMergeGreen(t *testing.T) {
	eachForge(t, func(t *testing.T, kind string) {
		// A green reading followed by a late check is not enough, and a
		// temporary error does not stop the wait.
		sequence := []string{"none", "stale", "success", "pending", "error", "success", "success"}
		e, fake := mergeEnv(t, kind, func(n int) string { return sequence[min(n, len(sequence))-1] })
		e.mustRun("update", "un")
		if len(fake.merges) != 1 || fake.merges[0]["sha"] != e.branch(fake.bare) {
			t.Fatalf("merges = %v", fake.merges)
		}
		if fake.readings != len(sequence) {
			t.Errorf("readings = %d", fake.readings)
		}
		if kind == "github" && fake.merges[0]["merge_method"] != "merge" {
			t.Errorf("merges = %v", fake.merges)
		}
		e.mustRun("list")
		if !strings.Contains(e.out.String(), "mergé (") {
			t.Errorf("list:\n%s", &e.out)
		}
	})
}

func TestMergeUsesAllowedMethod(t *testing.T) {
	e, fake := mergeEnv(t, "github", always("success"))
	fake.squash = true
	e.mustRun("update", "un")
	if len(fake.merges) != 1 || fake.merges[0]["merge_method"] != "squash" {
		t.Errorf("merges = %v", fake.merges)
	}
}

func TestNoMergeWithoutGreenCI(t *testing.T) {
	cases := map[string]struct{ ci, detail string }{
		"red":      {"failed", "CI en échec"},
		"absent":   {"none", "aucune CI"},
		"outdated": {"stale", "aucune CI"},
		"too long": {"pending", "toujours en cours"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			eachForge(t, func(t *testing.T, kind string) {
				e, fake := mergeEnv(t, kind, always(c.ci))
				e.write(e.paths.Config(), strings.Replace(e.read(e.paths.Config()), "ci_timeout: 45m", "ci_timeout: 400ms", 1))
				if e.run("update", "un") == 0 {
					t.Error("exit code should not be 0")
				}
				out := e.out.String()
				if !strings.Contains(out, "CI non verte") || !strings.Contains(out, c.detail) || !strings.Contains(out, "/mr/1") {
					t.Errorf("out:\n%s", out)
				}
				if len(fake.merges) != 0 {
					t.Error("merged")
				}
			})
		})
	}
}

func TestMajorIsNeverMerged(t *testing.T) {
	e, fake := mergeEnv(t, "gitlab", always("success"))
	e.mustRun("update", "un", "--major", "--until", "merge")
	if len(fake.merges) != 0 || fake.readings != 0 || !strings.Contains(e.out.String(), "MR ouverte") {
		t.Errorf("merges = %v\n%s", fake.merges, &e.out)
	}
}

func TestMergeRefused(t *testing.T) {
	eachForge(t, func(t *testing.T, kind string) {
		e, fake := mergeEnv(t, kind, always("success"))
		fake.refuse = true
		if e.run("update", "un") == 0 {
			t.Error("exit code should not be 0")
		}
		if out := e.out.String(); !strings.Contains(out, "MR ouverte") || !strings.Contains(out, "approbation requise") {
			t.Errorf("out:\n%s", out)
		}
	})
}

func TestMergeRefusedAfterLateCommit(t *testing.T) {
	e, fake := mergeEnv(t, "gitlab", nil)
	fake.ci = func(n int) string {
		if n == 2 { // someone pushes between the last reading and the merge
			defer e.git(fake.bare, "update-ref", "refs/heads/ravigote/deps", "main")
		}
		return "success"
	}
	if e.run("update", "un") == 0 || len(fake.merges) != 0 {
		t.Errorf("merges = %v\n%s", fake.merges, &e.out)
	}
}

func TestMergeStartsAfterAllDeliveries(t *testing.T) {
	e, fake := mergeEnv(t, "gitlab", always("success"))
	slow, _ := e.project("lent", "sleep 0.5; "+bump, "true")
	fake.ci = func(int) string {
		if e.branch(slow) == "" {
			t.Error("CI read before the last delivery")
		}
		return "success"
	}
	e.mustRun("update", "--all")
	if len(fake.merges) != 1 {
		t.Errorf("merges = %v", fake.merges)
	}
}

func TestInterruptedWaitLeavesMR(t *testing.T) {
	e, fake := mergeEnv(t, "gitlab", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.ctx, e.pace.Interval = ctx, time.Minute
	fake.ci = func(int) string {
		time.AfterFunc(50*time.Millisecond, cancel)
		return "success"
	}
	if e.run("update", "un") == 0 || len(fake.merges) != 0 {
		t.Errorf("merges = %v", fake.merges)
	}
	if out := e.out.String(); !strings.Contains(out, "MR ouverte") || !strings.Contains(out, "interrompue") {
		t.Errorf("out:\n%s", out)
	}
}
