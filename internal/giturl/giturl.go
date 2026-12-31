// Package giturl parses the remote URLs accepted by Git.
package giturl

import (
	"net/url"
	"regexp"
	"strings"

	"leblanc.io/ravigote/internal/i18n"
)

// URL is a parsed remote URL.
type URL struct {
	// Host identifies the forge. The port is only kept for HTTP URLs: an SSH
	// port says nothing about the API.
	Host string
	// Slug is the path of the project, subgroups included, without ".git".
	Slug string
	// Clean is the URL without any embedded password or token.
	Clean string
	// HadSecret reports that the original URL embedded credentials.
	HadSecret bool
}

var (
	scpLike  = regexp.MustCompile(`^(?:[^@/:\s]+@)?([^@/:\s\[\]]+):([^\s]+)$`)
	hostName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*(:[0-9]+)?$`)
)

// Looks reports whether raw has the form of a remote URL rather than a path.
func Looks(raw string) bool {
	return strings.Contains(raw, "://") || scpLike.MatchString(raw)
}

// Parse analyses raw. Errors never repeat the URL, which may hold a token.
func Parse(raw string) (URL, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		m := scpLike.FindStringSubmatch(raw)
		if m == nil {
			return URL{}, i18n.E("url.invalid")
		}
		return build(m[1], m[2], raw, false)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return URL{}, i18n.E("url.invalid")
	}
	host, secret := u.Hostname(), false
	switch u.Scheme {
	case "ssh":
		if _, has := u.User.Password(); has {
			secret = true
			u.User = url.User(u.User.Username())
		}
	case "http", "https":
		host = u.Host
		secret = u.User != nil
		u.User = nil
	default:
		return URL{}, i18n.E("url.scheme")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return URL{}, i18n.E("url.invalid")
	}
	return build(host, u.Path, u.String(), secret)
}

func build(host, path, clean string, secret bool) (URL, error) {
	slug := strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if !hostName.MatchString(host) || !strings.Contains(slug, "/") {
		return URL{}, i18n.E("url.invalid")
	}
	for _, part := range strings.Split(slug, "/") {
		if part == "" || part == "." || part == ".." {
			return URL{}, i18n.E("url.invalid")
		}
	}
	return URL{Host: strings.ToLower(host), Slug: slug, Clean: clean, HadSecret: secret}, nil
}

// Name returns the last segment of the slug.
func (u URL) Name() string {
	return u.Slug[strings.LastIndex(u.Slug, "/")+1:]
}

// Same reports whether both URLs designate the same project.
func (u URL) Same(other URL) bool {
	return u.Host == other.Host && strings.EqualFold(u.Slug, other.Slug)
}
