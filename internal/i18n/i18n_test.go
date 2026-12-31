package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestKeysMatchCode checks that every key used in the code is translated and
// that no translation is left unused.
func TestKeysMatchCode(t *testing.T) {
	literal := regexp.MustCompile(`"([a-z_]+(?:\.[a-z_]+)+)"`)
	call := regexp.MustCompile(`i18n\.[TE]\("([^"]+)"`)
	var source strings.Builder
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		source.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range call.FindAllStringSubmatch(source.String(), -1) {
		if !Has(m[1]) {
			t.Errorf("missing translation: %s", m[1])
		}
	}
	used := map[string]bool{}
	for _, m := range literal.FindAllStringSubmatch(source.String(), -1) {
		used[m[1]] = true
	}
	for _, key := range Keys() {
		if !used[key] {
			t.Errorf("unused translation: %s", key)
		}
	}
}
