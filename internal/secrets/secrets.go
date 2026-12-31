// Package secrets keeps the forge tokens out of the child processes, the logs
// and the messages.
package secrets

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const mask = "***"

// Redactor hides known values and URL credentials.
type Redactor struct{ values []string }

var urlCredentials = regexp.MustCompile(`(?i)\b(https?://)[^/\s@]+@|\b([a-z+]+://[^/\s:@]*:)[^/\s@]+@`)

// NewRedactor hides the current values of the given variables.
func NewRedactor(names []string) *Redactor {
	r := &Redactor{}
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); len(value) >= 4 {
			r.values = append(r.values, value)
		}
	}
	// The longest first, in case a value contains another one.
	slices.SortFunc(r.values, func(a, b string) int { return len(b) - len(a) })
	return r
}

// Redact returns text without the secrets.
func (r *Redactor) Redact(text string) string {
	for _, value := range r.values {
		text = strings.ReplaceAll(text, value, mask)
	}
	return urlCredentials.ReplaceAllString(text, "${1}${2}"+mask+"@")
}

// maxLine bounds the memory used by an output without line breaks.
const maxLine = 1 << 20

// Writer redacts what goes through it, line by line so that a secret split
// between two writes is still found. It is safe for concurrent use.
type Writer struct {
	mu  sync.Mutex
	red *Redactor
	out io.Writer
	buf []byte
}

// Writer returns a redacting writer in front of out.
func (r *Redactor) Writer(out io.Writer) *Writer { return &Writer{red: r, out: out} }

// Write implements io.Writer.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	end := bytes.LastIndexByte(w.buf, '\n') + 1
	if end == 0 && len(w.buf) > maxLine {
		end = len(w.buf)
	}
	if end > 0 {
		if _, err := io.WriteString(w.out, w.red.Redact(string(w.buf[:end]))); err != nil {
			return 0, err
		}
		w.buf = append(w.buf[:0], w.buf[end:]...)
	}
	return len(p), nil
}

// Flush writes the last incomplete line.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := io.WriteString(w.out, w.red.Redact(string(w.buf)))
	w.buf = nil
	return err
}

// WithoutTokens removes the forge tokens from env. It is meant for Claude,
// which needs its own credentials.
func WithoutTokens(env, tokenNames []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(tokenNames, name)
	})
}

// Sandbox removes the forge tokens and the Claude credentials from env. It is
// meant for the scripts and the tests.
func Sandbox(env, tokenNames []string) []string {
	return slices.DeleteFunc(WithoutTokens(env, tokenNames), func(entry string) bool {
		return strings.HasPrefix(entry, "ANTHROPIC_") || strings.HasPrefix(entry, "CLAUDE_")
	})
}
