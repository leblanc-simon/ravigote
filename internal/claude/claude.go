// Package claude asks Claude Code, in read-only mode, to write an update
// script.
package claude

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"leblanc.io/ravigote/internal/gitx"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/proc"
	"leblanc.io/ravigote/internal/secrets"
)

//go:embed prompt.md
var prompt string

//go:embed followup.md
var followup string

const schema = `{"type":"object","properties":{"script":{"type":"string"},"test_command":{"type":"string"},"notes":{"type":"string"}},"required":["script","test_command","notes"]}`

// The answer to a message also holds a reply.
const replySchema = `{"type":"object","properties":{"reply":{"type":"string"},"script":{"type":"string"},"test_command":{"type":"string"},"notes":{"type":"string"}},"required":["reply","script","test_command","notes"]}`

// Exchange is a message of the user and the reply of Claude.
type Exchange struct {
	User   string `json:"user"`
	Claude string `json:"claude,omitempty"` // empty for the message to answer
}

// Discussion is what Claude needs to go on with a review. It is sent again in
// full each time, because no session is kept on disk.
type Discussion struct {
	Exchanges   []Exchange `json:"discussion"`
	Script      string     `json:"script"`
	TestCommand string     `json:"test_command"`
}

// Request describes a generation.
type Request struct {
	Dir          string // up-to-date clone
	Model        string // empty for the default model
	MaxBudgetUSD float64
	TokenNames   []string // variables hidden from Claude
	Log          io.Writer
	Discussion   *Discussion // nil for the first proposal
}

// Proposal is the answer of Claude, to be reviewed by the user.
type Proposal struct {
	Script      string
	TestCommand string
	Notes       string
	CostUSD     float64
	Reply       string // only in a discussion
}

// Available checks that the claude binary is installed.
func Available() error {
	if _, err := exec.LookPath("claude"); err != nil {
		return i18n.E("claude.missing")
	}
	return nil
}

func arguments(req Request) ([]string, error) {
	text, form := prompt, schema
	if req.Discussion != nil {
		data, err := json.MarshalIndent(req.Discussion, "", "  ")
		if err != nil {
			return nil, err
		}
		text, form = prompt+"\n"+fmt.Sprintf(followup, data), replySchema
	}
	args := []string{"claude", "-p", text,
		"--restricted", "--strict-mcp-config",
		"--tools", "Read,Glob,Grep",
		"--permission-prompts", "none",
		"--no-session-persistence",
		"--max-budget-usd", strconv.FormatFloat(req.MaxBudgetUSD, 'f', -1, 64),
		"--output-format", "json",
		"--json-schema", form,
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	return args, nil
}

var unknownOption = regexp.MustCompile(`unknown option '([^']+)'`)

// Generate runs Claude and checks the form of its answer.
func Generate(ctx context.Context, req Request) (Proposal, error) {
	args, err := arguments(req)
	if err != nil {
		return Proposal{}, err
	}
	var stdout, stderr bytes.Buffer
	runErr := proc.Run(ctx, proc.Spec{
		Dir: req.Dir, Env: gitx.CleanEnv(secrets.WithoutTokens(os.Environ(), req.TokenNames)),
		Args: args, Stdout: &stdout, Stderr: io.MultiWriter(&stderr, req.Log),
	})
	if ctx.Err() != nil {
		return Proposal{}, ctx.Err()
	}
	if m := unknownOption.FindStringSubmatch(stderr.String()); runErr != nil && m != nil {
		return Proposal{}, i18n.E("claude.option_refused", m[1])
	}
	var answer struct {
		Subtype    string          `json:"subtype"`
		IsError    bool            `json:"is_error"`
		Result     string          `json:"result"`
		Errors     []string        `json:"errors"`
		CostUSD    float64         `json:"total_cost_usd"`
		Structured json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
		if runErr != nil {
			return Proposal{}, i18n.E("claude.failed", shorten(stderr.String()+" "+stdout.String(), runErr))
		}
		return Proposal{}, i18n.E("claude.invalid_answer")
	}
	if answer.IsError || runErr != nil {
		detail := strings.Join(append(answer.Errors, answer.Result), " ")
		if strings.TrimSpace(detail) == "" {
			detail = answer.Subtype
		}
		return Proposal{}, i18n.E("claude.failed_cost", shorten(detail, runErr), answer.CostUSD)
	}
	var output struct {
		Script      *string `json:"script"`
		TestCommand *string `json:"test_command"`
		Notes       *string `json:"notes"`
		Reply       *string `json:"reply"`
	}
	if len(answer.Structured) == 0 || json.Unmarshal(answer.Structured, &output) != nil ||
		output.Script == nil || output.TestCommand == nil || output.Notes == nil ||
		(req.Discussion != nil && output.Reply == nil) {
		return Proposal{}, i18n.E("claude.invalid_answer")
	}
	reply := ""
	if output.Reply != nil {
		reply = strings.TrimSpace(*output.Reply)
	}
	return Proposal{
		Reply:  reply,
		Script: *output.Script, TestCommand: strings.TrimSpace(*output.TestCommand),
		Notes: strings.TrimSpace(*output.Notes), CostUSD: answer.CostUSD,
	}, nil
}

func shorten(text string, err error) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		if err == nil {
			err = errors.New("?")
		}
		return err.Error()
	}
	if runes := []rune(text); len(runes) > 400 {
		return string(runes[:400]) + "…"
	}
	return text
}
