// Package script checks, compares and stores the update scripts.
package script

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"leblanc.io/ravigote/internal/fsx"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/textx"
)

// Template is the starting point of a script written by hand.
//
//go:embed template.sh
var Template string

// Read returns the content of a script, empty if it does not exist.
func Read(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}

// Normalize gives the script a single final line break.
func Normalize(content string) string {
	content = strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if content == "" {
		return ""
	}
	return content + "\n"
}

// Check refuses a script that is empty, hard to review or not valid Bash.
func Check(ctx context.Context, content string) error {
	if strings.TrimSpace(content) == "" {
		return i18n.E("script.empty")
	}
	if textx.HasHidden(content) {
		return i18n.E("script.hidden_characters")
	}
	cmd := exec.CommandContext(ctx, "bash", "-n")
	cmd.Stdin = strings.NewReader(content)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return i18n.E("script.syntax", detail)
	}
	return nil
}

// Diff returns the differences between two versions of a script.
func Diff(ctx context.Context, before, after string) (string, error) {
	dir, err := os.MkdirTemp("", "ravigote-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	old, updated := i18n.T("script.diff_old"), i18n.T("script.diff_new")
	if err := os.WriteFile(filepath.Join(dir, old), []byte(before), 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, updated), []byte(after), 0o600); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-prefix", "--", old, updated)
	cmd.Dir = dir
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		err = nil // the files differ
	}
	return string(out), err
}

// Save stores the script, readable by the user only.
func Save(path, content string) error { return fsx.WriteFile(path, []byte(content)) }
