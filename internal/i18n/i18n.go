// Package i18n resolves the English message keys used in the code into the
// text shown to the user.
package i18n

import (
	"embed"
	"fmt"

	"gopkg.in/yaml.v3"
)

const locale = "fr"

//go:embed locales/*.yaml
var files embed.FS

var messages = mustLoad(locale)

func mustLoad(name string) map[string]string {
	data, err := files.ReadFile("locales/" + name + ".yaml")
	if err != nil {
		panic(err)
	}
	var tree map[string]any
	if err := yaml.Unmarshal(data, &tree); err != nil {
		panic(fmt.Sprintf("locale %s: %v", name, err))
	}
	out := map[string]string{}
	flatten("", tree, out)
	return out
}

func flatten(prefix string, tree map[string]any, out map[string]string) {
	for key, value := range tree {
		if prefix != "" {
			key = prefix + "." + key
		}
		if sub, ok := value.(map[string]any); ok {
			flatten(key, sub, out)
			continue
		}
		out[key] = fmt.Sprint(value)
	}
}

// Has reports whether key is translated.
func Has(key string) bool {
	_, ok := messages[key]
	return ok
}

// Keys returns every translated key.
func Keys() []string {
	keys := make([]string, 0, len(messages))
	for key := range messages {
		keys = append(keys, key)
	}
	return keys
}

func lookup(key string) string {
	if message, ok := messages[key]; ok {
		return message
	}
	return key
}

// T translates key and formats it with args.
func T(key string, args ...any) string {
	if len(args) == 0 {
		return lookup(key)
	}
	return fmt.Sprintf(lookup(key), args...)
}

// E returns a translated error. Messages may use %w to wrap a cause.
func E(key string, args ...any) error {
	return fmt.Errorf(lookup(key), args...)
}
