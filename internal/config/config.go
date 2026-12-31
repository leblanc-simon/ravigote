// Package config reads, checks and edits the configuration file.
package config

import (
	"bytes"
	_ "embed"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"leblanc.io/ravigote/internal/giturl"
	"leblanc.io/ravigote/internal/i18n"
)

// Values of Project.Until.
const (
	UntilBranch = "branch"
	UntilMR     = "mr"
	UntilMerge  = "merge"
)

// Values of Forge.Type.
const (
	GitLab = "gitlab"
	GitHub = "github"
)

// Config is the content of config.yaml.
type Config struct {
	Branch    string           `yaml:"branch"`
	Parallel  int              `yaml:"parallel"`
	Timeout   Duration         `yaml:"timeout"`
	CITimeout Duration         `yaml:"ci_timeout"`
	Claude    Claude           `yaml:"claude"`
	Forges    map[string]Forge `yaml:"forges"`
	Projects  []Project        `yaml:"projects"`
}

// Claude holds the options of the script generation.
type Claude struct {
	Model        string  `yaml:"model"`
	MaxBudgetUSD float64 `yaml:"max_budget_usd"`
}

// Forge describes how to reach the API of a host.
type Forge struct {
	Type     string `yaml:"type"`
	TokenEnv string `yaml:"token_env"`
	API      string `yaml:"api,omitempty"`
}

// Project is a repository to update.
type Project struct {
	Name   string   `yaml:"name"`
	URL    string   `yaml:"url"`
	Target string   `yaml:"target"`
	Image  string   `yaml:"image"`
	Test   string   `yaml:"test"`
	Tags   []string `yaml:"tags,flow"`
	Until  string   `yaml:"until"`
}

// Duration is a time.Duration written like "30m".
type Duration time.Duration

// UnmarshalYAML implements yaml.Unmarshaler.
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	value, err := time.ParseDuration(node.Value)
	if err != nil || value <= 0 {
		return i18n.E("config.invalid_duration", node.Line, node.Value)
	}
	*d = Duration(value)
	return nil
}

//go:embed default.yaml
var defaultFile []byte

// Load reads the configuration. A missing file gives the default values.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = defaultFile, nil
	}
	if err != nil {
		return nil, err
	}
	cfg, err := parse(data)
	if err != nil {
		return nil, i18n.E("config.invalid", path, err)
	}
	return cfg, nil
}

func parse(data []byte) (*Config, error) {
	cfg := &Config{
		Branch: "ravigote/deps", Parallel: 2,
		Timeout: Duration(30 * time.Minute), CITimeout: Duration(45 * time.Minute),
		Claude: Claude{MaxBudgetUSD: 1},
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, translate(err)
	}
	for i := range cfg.Projects {
		if cfg.Projects[i].Until == "" {
			cfg.Projects[i].Until = UntilMR
		}
	}
	return cfg, cfg.validate()
}

var unknownField = regexp.MustCompile(`line (\d+): field (\S+) not found in type \S+`)

func translate(err error) error {
	if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
		return i18n.E("config.unknown_key", m[1], m[2])
	}
	return err
}

var (
	projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	branchName  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/+#@-]*$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	tokenLike   = regexp.MustCompile(`^(gh[a-z]_|github_pat_|glpat)`)
)

// ValidName reports whether name can designate a project. Names are used as
// file names.
func ValidName(name string) bool { return projectName.MatchString(name) }

func validBranch(name string) bool {
	return branchName.MatchString(name) && !strings.Contains(name, "..") &&
		!strings.Contains(name, "//") && !strings.Contains(name, "@{") &&
		!strings.HasSuffix(name, "/") && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, ".lock")
}

func (c *Config) validate() error {
	if !validBranch(c.Branch) {
		return i18n.E("config.invalid_branch", c.Branch)
	}
	if c.Parallel < 1 {
		return i18n.E("config.invalid_parallel")
	}
	if c.Claude.MaxBudgetUSD <= 0 {
		return i18n.E("config.invalid_budget")
	}
	for host, forge := range c.Forges {
		if forge.Type != GitLab && forge.Type != GitHub {
			return i18n.E("config.invalid_forge_type", host, forge.Type)
		}
		// The value is not repeated: it may be a token pasted by mistake.
		if !envName.MatchString(forge.TokenEnv) || tokenLike.MatchString(forge.TokenEnv) {
			return i18n.E("config.invalid_token_env", host)
		}
	}
	seen := map[string]bool{}
	for _, p := range c.Projects {
		if !ValidName(p.Name) {
			return i18n.E("config.invalid_name", p.Name)
		}
		if seen[p.Name] {
			return i18n.E("config.duplicate_name", p.Name)
		}
		seen[p.Name] = true
		if err := c.validateProject(p); err != nil {
			return i18n.E("config.invalid_project", p.Name, err)
		}
	}
	return nil
}

func (c *Config) validateProject(p Project) error {
	u, err := giturl.Parse(p.URL)
	if err != nil {
		return err
	}
	if u.HadSecret {
		return i18n.E("config.url_secret")
	}
	if !validBranch(p.Target) {
		return i18n.E("config.invalid_target", p.Target)
	}
	if p.Target == c.Branch {
		return i18n.E("config.target_is_branch", p.Target)
	}
	if strings.HasPrefix(p.Image, "-") || strings.ContainsAny(p.Image, " \t\n") {
		return i18n.E("config.invalid_image", p.Image)
	}
	if !ValidUntil(p.Until) {
		return i18n.E("config.invalid_until", p.Until)
	}
	return nil
}

// ValidUntil reports whether value is a known step.
func ValidUntil(value string) bool {
	return value == UntilBranch || value == UntilMR || value == UntilMerge
}

// Project returns the project called name.
func (c *Config) Project(name string) (Project, bool) {
	i := slices.IndexFunc(c.Projects, func(p Project) bool { return p.Name == name })
	if i < 0 {
		return Project{}, false
	}
	return c.Projects[i], true
}

// Forge returns the forge of a host.
func (c *Config) Forge(host string) (Forge, bool) {
	for name, forge := range c.Forges {
		if strings.EqualFold(name, host) {
			return forge, true
		}
	}
	return Forge{}, false
}

// TokenEnvs returns the names of all the variables that hold a token.
func (c *Config) TokenEnvs() []string {
	names := []string{"GITHUB_TOKEN", "GH_TOKEN", "GITLAB_TOKEN"}
	for _, forge := range c.Forges {
		if !slices.Contains(names, forge.TokenEnv) {
			names = append(names, forge.TokenEnv)
		}
	}
	return names
}

// NewForge returns the settings of a host seen for the first time. A token is
// never shared between two hosts: only the first GitLab uses GITLAB_TOKEN.
func (c *Config) NewForge(host string) Forge {
	if host == "github.com" {
		return Forge{Type: GitHub, TokenEnv: "GITHUB_TOKEN"}
	}
	env := "GITLAB_TOKEN"
	for _, forge := range c.Forges {
		if forge.TokenEnv == env {
			suffix := regexp.MustCompile(`[^A-Z0-9]+`).ReplaceAllString(strings.ToUpper(host), "_")
			return Forge{Type: GitLab, TokenEnv: env + "_" + suffix}
		}
	}
	return Forge{Type: GitLab, TokenEnv: env}
}
