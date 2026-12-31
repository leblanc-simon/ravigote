package secrets

import (
	"bytes"
	"slices"
	"testing"
)

func TestWriterRedactsSplitSecret(t *testing.T) {
	t.Setenv("MON_JETON", "abcdef123")
	var out bytes.Buffer
	w := NewRedactor([]string{"MON_JETON", "ABSENT"}).Writer(&out)
	for _, part := range []string{"jeton abc", "def123\nhttps://u:p@h/x ", "ssh://git@h/x abcdef", "123"} {
		if _, err := w.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	w.Flush()
	if got := out.String(); got != "jeton ***\nhttps://***@h/x ssh://git@h/x ***" {
		t.Errorf("got %q", got)
	}
}

func TestSandbox(t *testing.T) {
	env := []string{"PATH=/bin", "MON_JETON=x", "ANTHROPIC_API_KEY=x", "CLAUDE_CODE_OAUTH_TOKEN=x", "MON_JETON_BIS=y"}
	if got := Sandbox(env, []string{"MON_JETON"}); !slices.Equal(got, []string{"PATH=/bin", "MON_JETON_BIS=y"}) {
		t.Errorf("got %v", got)
	}
}
