package forge

import (
	"context"
	"net/http"
	"net/url"
)

type gitLab struct {
	*api
	project string
}

type gitLabMR struct {
	IID             int    `json:"iid"`
	WebURL          string `json:"web_url"`
	SourceProjectID int    `json:"source_project_id"`
	TargetProjectID int    `json:"target_project_id"`
}

func (g *gitLab) Find(ctx context.Context, branch, target string) (*MR, error) {
	query := url.Values{"state": {"opened"}, "source_branch": {branch}, "target_branch": {target}}
	var found []gitLabMR
	if err := g.call(ctx, http.MethodGet, g.project+"/merge_requests?"+query.Encode(), nil, &found); err != nil {
		return nil, err
	}
	for _, mr := range found {
		if mr.SourceProjectID == mr.TargetProjectID { // not from a fork
			return &MR{Number: mr.IID, URL: mr.WebURL}, nil
		}
	}
	return nil, nil
}

func (g *gitLab) Create(ctx context.Context, p Proposal) (*MR, error) {
	var mr gitLabMR
	err := g.call(ctx, http.MethodPost, g.project+"/merge_requests", map[string]string{
		"source_branch": p.Branch, "target_branch": p.Target, "title": p.Title, "description": p.Description,
	}, &mr)
	if err != nil {
		return nil, err
	}
	return &MR{Number: mr.IID, URL: mr.WebURL}, nil
}
