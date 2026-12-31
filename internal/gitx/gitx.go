// Package gitx runs the system Git without hooks and without questions.
package gitx

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/proc"
)

// Git runs commands in Dir. Log, if set, receives the commands and their
// error output.
type Git struct {
	Dir string
	Log io.Writer
}

// Error is a failed Git command.
type Error struct {
	Command string
	Stderr  string
	Err     error
}

func (e *Error) Error() string {
	detail := lastLines(e.Stderr, 3)
	if detail == "" {
		detail = e.Err.Error()
	}
	return i18n.T("git.failed", e.Command, detail)
}

func (e *Error) Unwrap() error { return e.Err }

// Run executes a Git command and returns its standard output.
func (g Git) Run(ctx context.Context, args ...string) (string, error) {
	if g.Log != nil {
		fmt.Fprintf(g.Log, "$ git %s\n", strings.Join(args, " "))
	}
	var stdout, stderr bytes.Buffer
	var errOut io.Writer = &stderr
	if g.Log != nil {
		errOut = io.MultiWriter(&stderr, g.Log)
	}
	full := append([]string{"git", "-c", "core.hooksPath=/dev/null", "-c", "core.quotePath=false"}, args...)
	err := proc.Run(ctx, proc.Spec{Dir: g.Dir, Env: environ(), Args: full, Stdout: &stdout, Stderr: errOut})
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return stdout.String(), &Error{Command: args[0], Stderr: stderr.String(), Err: err}
	}
	return stdout.String(), nil
}

// Line is Run with the surrounding white space removed.
func (g Git) Line(ctx context.Context, args ...string) (string, error) {
	out, err := g.Run(ctx, args...)
	return strings.TrimSpace(out), err
}

// repositoryVars would redirect Git to another repository, for instance when
// ravigote is started from a hook.
var repositoryVars = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_COMMON_DIR": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_NAMESPACE": true, "GIT_PREFIX": true,
}

// CleanEnv removes from env the variables that designate a repository.
func CleanEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if !repositoryVars[name] {
			out = append(out, entry)
		}
	}
	return out
}

func environ() []string {
	return append(CleanEnv(os.Environ()),
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		// An empty GIT_ASKPASS also disables core.askPass and SSH_ASKPASS.
		"GIT_ASKPASS=",
		"SSH_ASKPASS_REQUIRE=never",
		"GIT_SSH_COMMAND="+sshCommand()+" -o BatchMode=yes",
	)
}

// sshCommand keeps the SSH command the user has configured, if any.
var sshCommand = sync.OnceValue(func() string {
	if command := os.Getenv("GIT_SSH_COMMAND"); command != "" {
		return command
	}
	if out, err := exec.Command("git", "config", "--global", "--get", "core.sshCommand").Output(); err == nil {
		if command := strings.TrimSpace(string(out)); command != "" {
			return command
		}
	}
	if path := os.Getenv("GIT_SSH"); path != "" {
		return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	}
	return "ssh"
})

func lastLines(text string, n int) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

// DefaultBranch asks the remote for its default branch.
func DefaultBranch(ctx context.Context, url string) (string, error) {
	out, err := Git{}.Run(ctx, "ls-remote", "--symref", "--", url, "HEAD")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
			branch, _, _ := strings.Cut(ref, "\t")
			return branch, nil
		}
	}
	return "", i18n.E("git.no_default_branch")
}
