package pipeline

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/forge"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/runlog"
	"leblanc.io/ravigote/internal/state"
	"leblanc.io/ravigote/internal/workspace"
)

// Update delivers the updates, up to the step configured for each project or
// up to until if it is set. The merges only start once every project has been
// delivered; done is then called a second time for the projects concerned.
func (e *Engine) Update(ctx context.Context, projects []config.Project, until string, done func(Result)) []Result {
	results := e.each(ctx, projects, done, func(ctx context.Context, p config.Project, log *runlog.Log, result *Result) error {
		if until != "" {
			p.Until = until
		}
		return e.update(ctx, p, log, result)
	})
	e.merge(ctx, results, done)
	return results
}

func (e *Engine) update(ctx context.Context, p config.Project, log *runlog.Log, result *Result) error {
	if err := e.requireScript(p); err != nil {
		return err
	}
	if strings.TrimSpace(p.Test) == "" {
		return i18n.E("pipeline.test_required", p.Name)
	}
	var client forge.Client
	if p.Until != config.UntilBranch {
		var err error
		if client, err = forge.New(e.Config, p.URL); err != nil {
			return err
		}
	}

	e.Progress(p.Name, i18n.T("pipeline.preparing"))
	clone, err := workspace.Open(ctx, e.Paths, e.Config.Branch, p, log)
	if err != nil {
		return err
	}
	defer clone.Close()
	if err := clone.Protect(ctx); err != nil {
		return err
	}
	run, changes, err := e.apply(ctx, clone, p, log, result)
	if err != nil {
		return err
	}
	if len(changes.Files) == 0 {
		result.Status = state.UpToDate
		stale, err := clone.Stale(ctx)
		if stale {
			result.Detail = join(i18n.T("pipeline.stale_branch", clone.Branch), result.Detail)
		}
		return err
	}
	if err := e.test(ctx, clone, run, p, changes); err != nil {
		return err
	}

	subject := i18n.T("commit.subject")
	if err := clone.Commit(ctx, subject, e.Level); err != nil {
		return err
	}
	e.Progress(p.Name, i18n.T("pipeline.pushing"))
	sha, pushed, err := clone.Push(ctx)
	if err != nil {
		return err
	}
	note := i18n.T("pipeline.already_pushed", sha[:10])
	if pushed {
		note = i18n.T("pipeline.pushed", sha[:10])
	}
	result.Detail = join(note, result.Detail)
	if client == nil {
		result.Status = state.BranchPushed
		return nil
	}

	mr, err := open(ctx, client, forge.Proposal{
		Branch: clone.Branch, Target: p.Target, Title: subject,
		Description: e.Redactor.Redact(e.describe(p, changes.Files)),
	})
	if err != nil {
		return i18n.E("pipeline.mr_failed", note, err)
	}
	result.Status, result.URL = state.MROpened, mr.URL
	if p.Until == config.UntilMerge {
		if e.Level == Major {
			result.Detail = join(result.Detail, i18n.T("pipeline.major_not_merged"))
		} else {
			result.candidate = &candidate{client: client, mr: mr, sha: sha}
		}
	}
	return nil
}

// open reuses the merge request of the branch or creates it.
func open(ctx context.Context, client forge.Client, p forge.Proposal) (*forge.MR, error) {
	mr, err := client.Find(ctx, p.Branch, p.Target)
	if mr != nil || err != nil {
		return mr, err
	}
	mr, err = client.Create(ctx, p)
	var status *forge.StatusError
	if errors.As(err, &status) && (status.Code == http.StatusConflict || status.Code == http.StatusUnprocessableEntity) {
		// It may have been created in the meantime.
		if existing, findErr := client.Find(ctx, p.Branch, p.Target); findErr == nil && existing != nil {
			return existing, nil
		}
	}
	return mr, err
}

func (e *Engine) describe(p config.Project, files []string) string {
	list := make([]string, len(files))
	for i, file := range files {
		list[i] = "- " + code(file)
	}
	return i18n.T("mr.description", e.Level, strings.Join(list, "\n"), code(p.Test))
}

// code formats text as inline code, whatever it contains.
func code(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	fence := "`"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	if len(fence) > 1 {
		return fence + " " + text + " " + fence
	}
	return fence + text + fence
}
