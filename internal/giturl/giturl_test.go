package giturl

import "testing"

func TestParse(t *testing.T) {
	cases := []struct{ raw, host, slug, clean string }{
		{"git@hote.fr:a/b/c.git", "hote.fr", "a/b/c", "git@hote.fr:a/b/c.git"},
		{"ssh://git@hote.fr:2222/a/b.git", "hote.fr", "a/b", "ssh://git@hote.fr:2222/a/b.git"},
		{"https://hote.fr/a/b.git", "hote.fr", "a/b", "https://hote.fr/a/b.git"},
		{"https://hote.fr:8443/a/b", "hote.fr:8443", "a/b", "https://hote.fr:8443/a/b"},
		{"https://oauth2:secret@Hote.fr/a/b.git", "hote.fr", "a/b", "https://Hote.fr/a/b.git"},
		{"https://secret@hote.fr/a/b.git", "hote.fr", "a/b", "https://hote.fr/a/b.git"},
		{"hote:a/b", "hote", "a/b", "hote:a/b"},
	}
	for _, c := range cases {
		u, err := Parse(c.raw)
		if err != nil {
			t.Errorf("%s: %v", c.raw, err)
			continue
		}
		if u.Host != c.host || u.Slug != c.slug || u.Clean != c.clean {
			t.Errorf("%s: got %+v", c.raw, u)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	for _, raw := range []string{
		"", "/srv/git/a.git", "file:///srv/a/b.git", "https://hote.fr/seul", "ext::sh -c id",
		"-oProxyCommand=id:a/b", "ssh://-oProxyCommand=id/a/b", "git@hote.fr:a/../../b.git",
	} {
		if u, err := Parse(raw); err == nil {
			t.Errorf("%q accepted: %+v", raw, u)
		}
	}
}
