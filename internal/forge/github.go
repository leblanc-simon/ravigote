package forge

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

type gitHub struct {
	*api
	slug string
}

type gitHubPR struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	Head    struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

func (g *gitHub) Find(ctx context.Context, branch, target string) (*MR, error) {
	owner, _, _ := strings.Cut(g.slug, "/")
	query := url.Values{"state": {"open"}, "head": {owner + ":" + branch}, "base": {target}}
	var found []gitHubPR
	if err := g.call(ctx, http.MethodGet, "/repos/"+g.slug+"/pulls?"+query.Encode(), nil, &found); err != nil {
		return nil, err
	}
	for _, pr := range found {
		if pr.Head.Ref == branch { // GitHub ignores a filter it does not understand
			return &MR{Number: pr.Number, URL: pr.HTMLURL}, nil
		}
	}
	return nil, nil
}

func (g *gitHub) Create(ctx context.Context, p Proposal) (*MR, error) {
	var pr gitHubPR
	err := g.call(ctx, http.MethodPost, "/repos/"+g.slug+"/pulls", map[string]string{
		"head": p.Branch, "base": p.Target, "title": p.Title, "body": p.Description,
	}, &pr)
	if err != nil {
		return nil, err
	}
	return &MR{Number: pr.Number, URL: pr.HTMLURL}, nil
}
