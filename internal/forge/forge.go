// Package forge opens merge requests through the GitLab and GitHub APIs.
package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/giturl"
	"leblanc.io/ravigote/internal/i18n"
)

// MR is a merge request, or a pull request.
type MR struct {
	Number int
	URL    string
}

// Proposal is the content of a merge request.
type Proposal struct {
	Branch      string
	Target      string
	Title       string
	Description string
}

// Client talks to one project of a forge.
type Client interface {
	// Find returns the open merge request of the branch, nil if there is none.
	Find(ctx context.Context, branch, target string) (*MR, error)
	Create(ctx context.Context, p Proposal) (*MR, error)
	// CI reads the state of the checks of a commit of the merge request.
	CI(ctx context.Context, mr *MR, sha string) (CI, error)
	// Merge accepts the merge request if sha is still its last commit.
	Merge(ctx context.Context, mr *MR, sha string) error
}

// ErrUnreachable marks the network errors.
var ErrUnreachable = errors.New("unreachable")

// New returns the client of a project. It fails if the token is missing.
func New(cfg *config.Config, repository string) (Client, error) {
	u, err := giturl.Parse(repository)
	if err != nil {
		return nil, err
	}
	settings, ok := cfg.Forge(u.Host)
	if !ok {
		return nil, i18n.E("forge.unknown", u.Host)
	}
	token := strings.TrimSpace(os.Getenv(settings.TokenEnv))
	if token == "" {
		return nil, i18n.E("forge.no_token", settings.TokenEnv)
	}
	base := settings.API
	if base == "" {
		switch {
		case settings.Type == config.GitLab:
			base = "https://" + u.Host + "/api/v4"
		case u.Host == "github.com":
			base = "https://api.github.com"
		default:
			base = "https://" + u.Host + "/api/v3" // GitHub Enterprise Server
		}
	}
	api := &api{base: strings.TrimSuffix(base, "/"), token: token, http: &http.Client{
		Timeout: 30 * time.Second,
		// The token must not follow a redirection to another host, and a
		// redirected POST would become a GET.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			first := via[0]
			if len(via) > 5 || first.Method != http.MethodGet || req.URL.Host != first.URL.Host || req.URL.Scheme != first.URL.Scheme {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}}
	if settings.Type == config.GitHub {
		api.accept = "application/vnd.github+json"
		return &gitHub{api: api, slug: u.Slug}, nil
	}
	return &gitLab{api: api, project: "/projects/" + url.PathEscape(u.Slug)}, nil
}

// StatusError is an answer other than 2xx.
type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string { return i18n.T("forge.status", e.Code, e.Message) }

type api struct {
	base, token, accept string
	http                *http.Client
}

func (a *api) call(ctx context.Context, method, path string, body, out any) error {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("User-Agent", "ravigote")
	if a.accept != "" {
		req.Header.Set("Accept", a.accept)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return unreachable(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return unreachable(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &StatusError{Code: resp.StatusCode, Message: message(data)}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return i18n.E("forge.invalid_answer")
	}
	return nil
}

func unreachable(err error) error {
	return &networkError{i18n.E("forge.unreachable", err)}
}

type networkError struct{ error }

func (e *networkError) Unwrap() error        { return e.error }
func (e *networkError) Is(target error) bool { return target == ErrUnreachable }

// message extracts the reason given by the forge.
func message(data []byte) string {
	var answer map[string]any
	text := ""
	if json.Unmarshal(data, &answer) == nil {
		var parts []string
		for _, key := range []string{"message", "error", "error_description", "errors"} {
			switch value := answer[key].(type) {
			case nil:
			case string:
				parts = append(parts, value)
			default:
				encoded, _ := json.Marshal(value)
				parts = append(parts, string(encoded))
			}
		}
		text = strings.Join(parts, " ")
	}
	if text == "" {
		return i18n.T("forge.no_reason")
	}
	if runes := []rune(text); len(runes) > 300 {
		return string(runes[:300]) + "…"
	}
	return text
}
