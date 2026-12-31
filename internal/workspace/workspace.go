// Package workspace manages the private clones in which the work is done.
package workspace

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/fsx"
	"leblanc.io/ravigote/internal/gitx"
	"leblanc.io/ravigote/internal/i18n"
)

// Clone is the locked working copy of a project.
type Clone struct {
	Dir     string
	Branch  string // working branch
	Base    string // commit of the target branch
	git     gitx.Git
	target  string // remote-tracking name of the target
	unlock  func()
	exclude []string // pathspecs that keep Git out of the submodules
}

// Open locks the project, then clones or refreshes it and recreates the
// working branch from the target branch.
func Open(ctx context.Context, paths config.Paths, branch string, p config.Project, log io.Writer) (*Clone, error) {
	unlock, err := fsx.TryLock(paths.Lock(p.Name))
	if errors.Is(err, fsx.ErrLocked) {
		return nil, i18n.E("workspace.locked")
	}
	if err != nil {
		return nil, err
	}
	dir := paths.Clone(p.Name)
	c := &Clone{
		Dir: dir, Branch: branch, target: "refs/remotes/origin/" + p.Target,
		git: gitx.Git{Dir: dir, Log: log}, unlock: unlock,
	}
	if err := c.refresh(ctx, p); err != nil {
		unlock()
		return nil, err
	}
	return c, nil
}

// Close releases the lock.
func (c *Clone) Close() { c.unlock() }

func (c *Clone) refresh(ctx context.Context, p config.Project) error {
	if !c.usable(ctx, p.URL) {
		if err := c.clone(ctx, p.URL); err != nil {
			return err
		}
	} else {
		// The project lock is held: these files come from an interrupted run.
		for _, name := range []string{"index.lock", "HEAD.lock", "config.lock"} {
			_ = os.Remove(filepath.Join(c.Dir, ".git", name))
		}
		if _, err := c.git.Run(ctx, "fetch", "--prune", "--no-recurse-submodules", "origin",
			"+refs/heads/*:refs/remotes/origin/*"); err != nil {
			return err
		}
	}
	base, err := c.git.Line(ctx, "rev-parse", "--verify", "--quiet", c.target+"^{commit}")
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return i18n.E("workspace.no_target", p.Target)
	}
	c.Base = base
	if _, err := c.git.Run(ctx, "checkout", "-f", "--no-track", "--no-recurse-submodules", "-B", c.Branch, base); err != nil {
		return err
	}
	// Ignored files are kept: they are caches. The second -f also removes the
	// untracked repositories.
	if _, err := c.git.Run(ctx, "clean", "-ffdq"); err != nil {
		return err
	}
	return c.findSubmodules(ctx)
}

func (c *Clone) usable(ctx context.Context, url string) bool {
	if info, err := os.Stat(filepath.Join(c.Dir, ".git")); err != nil || !info.IsDir() {
		return false
	}
	current, err := c.git.Line(ctx, "config", "--local", "--get", "remote.origin.url")
	return err == nil && current == url
}

// clone replaces the directory only once the new clone is complete.
func (c *Clone) clone(ctx context.Context, url string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	parent := filepath.Dir(c.Dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".clone-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	git := gitx.Git{Dir: parent, Log: c.git.Log}
	if _, err := git.Run(ctx, "clone", "--no-checkout", "--quiet", "--", url, tmp); err != nil {
		return err
	}
	if err := os.RemoveAll(c.Dir); err != nil {
		return err
	}
	return os.Rename(tmp, c.Dir)
}

// findSubmodules prepares the pathspecs that exclude the submodules. They are
// not initialised, and a script running in a container could otherwise put
// there a repository whose settings make Git run a command on the host.
func (c *Clone) findSubmodules(ctx context.Context) error {
	out, err := c.git.Run(ctx, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	c.exclude = []string{"--", "."}
	for _, entry := range strings.Split(out, "\x00") {
		info, path, _ := strings.Cut(entry, "\t")
		if strings.HasPrefix(info, "160000 ") {
			c.exclude = append(c.exclude, ":(exclude,top,literal)"+path)
		}
	}
	return nil
}
