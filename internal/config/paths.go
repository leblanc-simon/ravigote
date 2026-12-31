package config

import (
	"os"
	"path/filepath"
)

// Paths locates the files of the tool.
type Paths struct {
	ConfigDir string
	CacheDir  string
	StateDir  string
}

// DefaultPaths follows the XDG variables. Relative values are ignored, as the
// specification requires.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	dir := func(variable, fallback string) string {
		base := os.Getenv(variable)
		if !filepath.IsAbs(base) {
			base = filepath.Join(home, fallback)
		}
		return filepath.Join(base, "ravigote")
	}
	return Paths{
		ConfigDir: dir("XDG_CONFIG_HOME", ".config"),
		CacheDir:  dir("XDG_CACHE_HOME", ".cache"),
		StateDir:  dir("XDG_STATE_HOME", ".local/state"),
	}, nil
}

func (p Paths) Config() string            { return filepath.Join(p.ConfigDir, "config.yaml") }
func (p Paths) Script(name string) string { return filepath.Join(p.ConfigDir, "scripts", name+".sh") }
func (p Paths) Clone(name string) string  { return filepath.Join(p.CacheDir, "repos", name) }
func (p Paths) State() string             { return filepath.Join(p.StateDir, "state.json") }
func (p Paths) Logs() string              { return filepath.Join(p.StateDir, "logs") }
func (p Paths) Lock(name string) string   { return filepath.Join(p.StateDir, "locks", name+".lock") }

// HasScript reports whether the project has an update script.
func (p Paths) HasScript(name string) bool {
	info, err := os.Stat(p.Script(name))
	return err == nil && info.Mode().IsRegular()
}
