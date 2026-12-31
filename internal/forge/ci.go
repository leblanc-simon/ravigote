package forge

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"leblanc.io/ravigote/internal/i18n"
)

// CIState is the state of the checks of a commit.
type CIState int

// Possible states. The zero value never allows a merge.
const (
	CINone    CIState = iota // nothing has run for this commit
	CIPending                // still running
	CIPassed                 // finished and successful
	CIFailed                 // finished, or stopped, without success
)

// CI is a reading of the checks of a commit.
type CI struct {
	State  CIState
	Detail string // names what failed
}

// CI implements Client. The merge request and its pipeline are updated a little
// after the push: a pipeline of another commit counts as no pipeline.
func (g *gitLab) CI(ctx context.Context, mr *MR, sha string) (CI, error) {
	var answer struct {
		State    string `json:"state"`
		SHA      string `json:"sha"`
		Pipeline *struct {
			SHA    string `json:"sha"`
			Status string `json:"status"`
		} `json:"head_pipeline"`
	}
	if err := g.call(ctx, http.MethodGet, g.path(mr), nil, &answer); err != nil {
		return CI{}, err
	}
	if answer.State != "opened" {
		return CI{}, i18n.E("forge.not_open", answer.State)
	}
	if answer.SHA != sha || answer.Pipeline == nil || answer.Pipeline.SHA != sha {
		return CI{State: CINone}, nil
	}
	switch status := answer.Pipeline.Status; status {
	case "success":
		return CI{State: CIPassed}, nil
	case "failed", "canceled", "canceling", "skipped", "manual":
		return CI{State: CIFailed, Detail: i18n.T("forge.pipeline", status)}, nil
	default:
		return CI{State: CIPending}, nil
	}
}

// Merge implements Client.
func (g *gitLab) Merge(ctx context.Context, mr *MR, sha string) error {
	var answer struct {
		State string `json:"state"`
	}
	if err := g.call(ctx, http.MethodPut, g.path(mr)+"/merge", map[string]string{"sha": sha}, &answer); err != nil {
		return err
	}
	if answer.State != "merged" {
		return i18n.E("forge.not_merged", answer.State)
	}
	return nil
}

func (g *gitLab) path(mr *MR) string {
	return g.project + "/merge_requests/" + strconv.Itoa(mr.Number)
}

// CI implements Client. It combines the check runs and the older statuses.
func (g *gitHub) CI(ctx context.Context, _ *MR, sha string) (CI, error) {
	commit := "/repos/" + g.slug + "/commits/" + sha
	var failed []string
	passed, pending := false, false

	for page, seen := 1, 0; ; page++ {
		var answer struct {
			Total int `json:"total_count"`
			Runs  []struct {
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}
		if err := g.call(ctx, http.MethodGet, commit+"/check-runs?"+query.Encode(), nil, &answer); err != nil {
			return CI{}, err
		}
		for _, run := range answer.Runs {
			switch {
			case run.Status != "completed":
				pending = true
			case run.Conclusion == "success":
				passed = true
			case run.Conclusion == "neutral" || run.Conclusion == "skipped":
				// Neither blocks a merge nor proves that something was tested.
			default:
				failed = append(failed, run.Name)
			}
		}
		seen += len(answer.Runs)
		if seen >= answer.Total {
			break
		}
		if len(answer.Runs) == 0 {
			pending = true // the list changed while it was read
			break
		}
	}

	var combined struct {
		State string `json:"state"`
		Total int    `json:"total_count"`
	}
	if err := g.call(ctx, http.MethodGet, commit+"/status", nil, &combined); err != nil {
		return CI{}, err
	}
	if combined.Total > 0 { // "pending" without any status means "no status"
		switch combined.State {
		case "success":
			passed = true
		case "pending":
			pending = true
		default:
			failed = append(failed, i18n.T("forge.commit_status", combined.State))
		}
	}

	switch {
	case len(failed) > 0:
		return CI{State: CIFailed, Detail: strings.Join(failed, ", ")}, nil
	case pending:
		return CI{State: CIPending}, nil
	case passed:
		return CI{State: CIPassed}, nil
	}
	return CI{State: CINone}, nil
}

// Merge implements Client. It uses the first method that the repository allows.
func (g *gitHub) Merge(ctx context.Context, mr *MR, sha string) error {
	var repository struct {
		Merge  bool `json:"allow_merge_commit"`
		Squash bool `json:"allow_squash_merge"`
		Rebase bool `json:"allow_rebase_merge"`
	}
	if err := g.call(ctx, http.MethodGet, "/repos/"+g.slug, nil, &repository); err != nil {
		return err
	}
	method := "merge" // also when the token cannot see the settings
	switch {
	case repository.Merge:
	case repository.Squash:
		method = "squash"
	case repository.Rebase:
		method = "rebase"
	}
	var answer struct {
		Merged  bool   `json:"merged"`
		Message string `json:"message"`
	}
	path := "/repos/" + g.slug + "/pulls/" + strconv.Itoa(mr.Number) + "/merge"
	if err := g.call(ctx, http.MethodPut, path, map[string]string{"sha": sha, "merge_method": method}, &answer); err != nil {
		return err
	}
	if !answer.Merged {
		return i18n.E("forge.not_merged", answer.Message)
	}
	return nil
}
