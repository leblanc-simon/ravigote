// Package pipeline applies the update scripts to the projects.
package pipeline

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"time"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/runlog"
	"leblanc.io/ravigote/internal/runner"
	"leblanc.io/ravigote/internal/secrets"
	"leblanc.io/ravigote/internal/state"
	"leblanc.io/ravigote/internal/textx"
	"leblanc.io/ravigote/internal/workspace"
)

// Levels given to the scripts.
const (
	Minor = "minor"
	Major = "major"
)

// Engine runs the projects.
type Engine struct {
	Config   *config.Config
	Paths    config.Paths
	Level    string
	Parallel int
	Pace     Pace
	Redactor *secrets.Redactor
	// Progress is called at each step, possibly from several goroutines.
	Progress func(project, step string)
}

// Result is the outcome of a project.
type Result struct {
	Project string
	Status  state.Status
	Changed bool // the script changed tracked files
	Detail  string
	URL     string
	Diff    string
	// Incomplete reports that the merge asked for did not take place.
	Incomplete bool

	candidate *candidate // set when a merge must follow
}

// OK reports whether the project succeeded.
func (r Result) OK() bool {
	if r.Incomplete {
		return false
	}
	switch r.Status {
	case state.UpToDate, state.BranchPushed, state.MROpened, state.Merged:
		return true
	}
	return r.Status == "" // a successful simulation
}

// failure is an error that has its own status.
type failure struct {
	status state.Status
	err    error
}

func (f *failure) Error() string { return f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

// each runs task for every project, at most Parallel at a time. The results
// keep the order of the projects.
func (e *Engine) each(ctx context.Context, projects []config.Project, done func(Result),
	task func(context.Context, config.Project, *runlog.Log, *Result) error) []Result {
	results := make([]Result, len(projects))
	slots := make(chan struct{}, e.Parallel)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, p := range projects {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			results[i] = e.one(ctx, p, task)
			mu.Lock()
			defer mu.Unlock()
			done(results[i])
		}()
	}
	wg.Wait()
	return results
}

func (e *Engine) one(ctx context.Context, p config.Project,
	task func(context.Context, config.Project, *runlog.Log, *Result) error) Result {
	result := Result{Project: p.Name}
	limit := time.Duration(e.Config.Timeout)
	ctx, cancel := context.WithTimeoutCause(ctx, limit, i18n.E("error.timeout", limit))
	defer cancel()

	log, err := runlog.Create(e.Paths, p.Name, e.Redactor)
	if err == nil {
		if err = ctx.Err(); err == nil {
			err = task(ctx, p, log, &result)
		}
		if err != nil {
			_, _ = log.Write([]byte("\n" + err.Error() + "\n"))
		}
		log.Close()
	}
	if err != nil {
		result.Status, result.Detail = state.Failed, err.Error()
		var known *failure
		switch {
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil:
			result.Detail = context.Cause(ctx).Error()
		case errors.Is(err, context.Canceled):
			result.Detail = i18n.T("pipeline.interrupted")
		case errors.As(err, &known):
			result.Status = known.status
		}
		if log != nil && result.Status != state.NoScript {
			result.Detail = i18n.T("pipeline.see_log", result.Detail, log.Path)
		}
	}
	result.Detail = e.clean(result.Detail)
	result.Diff = e.clean(result.Diff)
	return result
}

func (e *Engine) clean(text string) string { return textx.Visible(e.Redactor.Redact(text)) }

func (e *Engine) requireScript(p config.Project) error {
	if !e.Paths.HasScript(p.Name) {
		return &failure{state.NoScript, i18n.E("pipeline.no_script", p.Name)}
	}
	return nil
}

// apply runs the script in the clone and stages its changes.
func (e *Engine) apply(ctx context.Context, clone *workspace.Clone, p config.Project, log *runlog.Log, result *Result) (runner.Runner, workspace.Changes, error) {
	run := runner.Runner{
		Name: p.Name, Dir: clone.Dir, Image: p.Image, Level: e.Level,
		TokenNames: e.Config.TokenEnvs(), Log: log,
	}
	e.Progress(p.Name, i18n.T("pipeline.running_script", e.Level))
	if err := run.Script(ctx, e.Paths.Script(p.Name)); err != nil {
		return run, workspace.Changes{}, commandFailure(state.ScriptFailed, err)
	}
	changes, err := clone.Stage(ctx)
	if err != nil {
		return run, changes, err
	}
	result.Changed = len(changes.Files) > 0
	if len(changes.NewFiles) > 0 {
		result.Detail = i18n.T("pipeline.new_files", enumerate(changes.NewFiles))
	}
	return run, changes, nil
}

// test runs the test command on the staged changes.
func (e *Engine) test(ctx context.Context, clone *workspace.Clone, run runner.Runner, p config.Project, changes workspace.Changes) error {
	e.Progress(p.Name, i18n.T("pipeline.running_tests"))
	if err := run.Test(ctx, p.Test); err != nil {
		return commandFailure(state.TestsFailed, err)
	}
	return clone.Verify(ctx, changes)
}

// commandFailure gives its own status to a command that ran and failed.
func commandFailure(status state.Status, err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return &failure{status, i18n.E("pipeline.exit_code", exit.ExitCode())}
	}
	return err
}

func enumerate(files []string) string {
	const limit = 5
	if len(files) > limit {
		return i18n.T("pipeline.more_files", strings.Join(files[:limit], ", "), len(files)-limit)
	}
	return strings.Join(files, ", ")
}

// Check simulates the update: nothing is committed or pushed.
func (e *Engine) Check(ctx context.Context, projects []config.Project, done func(Result)) []Result {
	return e.each(ctx, projects, done, e.check)
}

func (e *Engine) check(ctx context.Context, p config.Project, log *runlog.Log, result *Result) error {
	if err := e.requireScript(p); err != nil {
		return err
	}
	e.Progress(p.Name, i18n.T("pipeline.preparing"))
	clone, err := workspace.Open(ctx, e.Paths, e.Config.Branch, p, log)
	if err != nil {
		return err
	}
	defer clone.Close()
	run, changes, err := e.apply(ctx, clone, p, log, result)
	if err != nil {
		return err
	}
	if len(changes.Files) == 0 {
		result.Status = state.UpToDate
		return nil
	}
	if result.Diff, err = clone.Diff(ctx); err != nil {
		return err
	}
	if p.Test == "" {
		result.Detail = join(i18n.T("pipeline.no_test"), result.Detail)
		return nil
	}
	return e.test(ctx, clone, run, p, changes)
}

func join(details ...string) string {
	var out []string
	for _, detail := range details {
		if detail != "" {
			out = append(out, detail)
		}
	}
	return strings.Join(out, " ; ")
}
