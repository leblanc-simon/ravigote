package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"leblanc.io/ravigote/internal/forge"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/runlog"
	"leblanc.io/ravigote/internal/state"
)

// Pace sets the rhythm of the CI polling.
type Pace struct {
	Interval time.Duration // between two readings
	Absent   time.Duration // time left to a CI to appear
}

// DefaultPace is the rhythm used outside the tests.
var DefaultPace = Pace{Interval: 15 * time.Second, Absent: 2 * time.Minute}

// candidate is a merge request waiting for its CI.
type candidate struct {
	client forge.Client
	mr     *forge.MR
	sha    string
}

// maxReadErrors is the number of consecutive temporary errors tolerated.
const maxReadErrors = 5

// merge waits for the CI of every candidate, then merges the green ones. It
// starts once all the projects have been delivered.
func (e *Engine) merge(ctx context.Context, results []Result, done func(Result)) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := range results {
		if results[i].candidate == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.mergeOne(ctx, &results[i])
			mu.Lock()
			defer mu.Unlock()
			done(results[i])
		}()
	}
	wg.Wait()
}

func (e *Engine) mergeOne(ctx context.Context, result *Result) {
	log, err := runlog.Create(e.Paths, result.Project, e.Redactor)
	if err == nil {
		defer log.Close()
		e.Progress(result.Project, i18n.T("pipeline.waiting_ci"))
		err = e.waitAndMerge(ctx, result.candidate, log)
	}
	note := i18n.T("pipeline.merged", result.candidate.sha[:10])
	result.Status = state.Merged
	if err != nil {
		note, result.Status = err.Error(), state.Failed
		var known *failure
		var refused *forge.StatusError
		switch {
		case errors.Is(err, context.Canceled):
			// The merge request stays open and nothing went wrong with it.
			note, result.Status, result.Incomplete = i18n.T("pipeline.wait_interrupted"), state.MROpened, true
		case errors.As(err, &known):
			result.Status = known.status
		case errors.As(err, &refused) && refused.Code < 500:
			result.Status, result.Incomplete = state.MROpened, true
		}
		if log != nil {
			fmt.Fprintln(log, note)
		}
	}
	result.Detail = e.clean(join(note, result.Detail))
}

func (e *Engine) waitAndMerge(ctx context.Context, c *candidate, log io.Writer) error {
	if err := e.waitCI(ctx, c, log); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fmt.Fprintf(log, "merge %s\n", c.sha)
	// Once sent, the request is not interrupted: its outcome would be unknown.
	ctx = context.WithoutCancel(ctx)
	// The forge itself refuses the merge if the commit is no longer the last.
	if err := c.client.Merge(ctx, c.mr, c.sha); err != nil {
		return i18n.E("pipeline.merge_refused", err)
	}
	return nil
}

// waitCI returns nil once two consecutive readings are green, because some
// checks appear late.
func (e *Engine) waitCI(ctx context.Context, c *candidate, log io.Writer) error {
	limit := time.Duration(e.Config.CITimeout)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := time.Now()
	green, failures := 0, 0
	for {
		ci, err := c.client.CI(ctx, c.mr, c.sha)
		fmt.Fprintf(log, "CI %s: state=%d %s err=%v\n", c.sha, ci.State, ci.Detail, err)
		switch {
		case ctx.Err() != nil: // handled below
		case err != nil:
			green = 0
			if failures++; !temporary(err) || failures >= maxReadErrors {
				return i18n.E("pipeline.ci_unreadable", err)
			}
		default:
			failures = 0
			switch ci.State {
			case forge.CIPassed:
				if green++; green == 2 {
					return nil
				}
			case forge.CIFailed:
				return &failure{state.CINotGreen, i18n.E("pipeline.ci_failed", ci.Detail)}
			case forge.CINone:
				green = 0
				if time.Since(start) >= e.Pace.Absent {
					return &failure{state.CINotGreen, i18n.E("pipeline.ci_absent", e.Pace.Absent)}
				}
			default:
				green = 0
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return &failure{state.CINotGreen, i18n.E("pipeline.ci_too_long", limit)}
			}
			return ctx.Err()
		case <-time.After(e.Pace.Interval):
		}
	}
}

// temporary reports whether a reading is worth another try.
func temporary(err error) bool {
	var status *forge.StatusError
	if errors.As(err, &status) {
		return status.Code >= 500 || status.Code == http.StatusTooManyRequests
	}
	return errors.Is(err, forge.ErrUnreachable)
}
