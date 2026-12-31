// Package workspace manages the private clones in which the work is done.
package workspace

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/fsx"
	"leblanc.io/ravigote/internal/gitx"
	"leblanc.io/ravigote/internal/i18n"
)

// Clone is the locked working copy of a project.
type Clone struct {
	Dir    string
	Branch string // working branch
	Base   string // commit of the target branch
	git    gitx.Git
	target string // remote-tracking name of the target
	unlock func()

	submodules []string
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
	if err := c.findSubmodules(ctx); err != nil {
		return err
	}
	if _, err := c.git.Run(ctx, "checkout", "-f", "--no-track", "--no-recurse-submodules", "-B", c.Branch, base); err != nil {
		return err
	}
	// Ignored files are kept: they are caches. The second -f also removes the
	// untracked repositories.
	_, err = c.git.Run(ctx, "clean", "-ffdq")
	return err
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

// findSubmodules lists the submodules of the previous run and of the new base,
// then empties them. They are never initialised. A script, even in a container,
// could put there a repository whose settings make Git run a command on the
// host, so Git must not enter them.
func (c *Clone) findSubmodules(ctx context.Context) error {
	index, err := c.git.Run(ctx, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	tree, err := c.git.Run(ctx, "ls-tree", "-r", "-z", "--full-tree", c.Base)
	if err != nil {
		return err
	}
	c.submodules = nil
	for _, entry := range strings.Split(index+tree, "\x00") {
		info, path, _ := strings.Cut(entry, "\t")
		if strings.HasPrefix(info, "160000 ") && !slices.Contains(c.submodules, path) {
			c.submodules = append(c.submodules, path)
		}
	}
	return c.emptySubmodules()
}

func (c *Clone) emptySubmodules() error {
	if len(c.submodules) == 0 {
		return nil
	}
	// os.Root refuses to follow a symbolic link out of the clone.
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, path := range c.submodules {
		if err := root.RemoveAll(path); err != nil {
			return i18n.E("workspace.submodule", path, err)
		}
	}
	return nil
}

// tracked returns the pathspecs of everything but the submodules.
func (c *Clone) tracked() []string {
	specs := []string{"--", "."}
	for _, path := range c.submodules {
		specs = append(specs, ":(exclude,top,literal)"+path)
	}
	return specs
}

// Changes describes what the script did.
type Changes struct {
	Files    []string // tracked files that changed, now in the index
	NewFiles []string // untracked files, left aside
	Tree     string   // content of the index
}

// Stage adds the tracked files that changed to the index and lists the new
// files, which are never committed.
func (c *Clone) Stage(ctx context.Context) (Changes, error) {
	var changes Changes
	if err := c.checkHead(ctx); err != nil {
		return changes, err
	}
	if err := c.emptySubmodules(); err != nil {
		return changes, err
	}
	if _, err := c.git.Run(ctx, append([]string{"add", "-u"}, c.tracked()...)...); err != nil {
		return changes, err
	}
	out, err := c.git.Run(ctx, "diff", "--cached", "--name-only", "--no-renames", "-z")
	if err != nil {
		return changes, err
	}
	changes.Files = split(out)
	out, err = c.git.Run(ctx, "ls-files", "--others", "--exclude-standard", "--directory", "--no-empty-directory", "-z")
	if err != nil {
		return changes, err
	}
	changes.NewFiles = split(out)
	changes.Tree, err = c.git.Line(ctx, "write-tree")
	return changes, err
}

// Verify checks that the tests touched neither the commits nor the index.
func (c *Clone) Verify(ctx context.Context, changes Changes) error {
	if err := c.checkHead(ctx); err != nil {
		return err
	}
	tree, err := c.git.Line(ctx, "write-tree")
	if err != nil {
		return err
	}
	if tree != changes.Tree {
		return i18n.E("workspace.git_used")
	}
	return c.emptySubmodules()
}

// checkHead enforces the contract: the script and the tests do not use Git.
func (c *Clone) checkHead(ctx context.Context) error {
	branch, err := c.git.Line(ctx, "rev-parse", "--symbolic-full-name", "HEAD")
	if err != nil {
		return err
	}
	head, err := c.git.Line(ctx, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if branch != "refs/heads/"+c.Branch || head != c.Base {
		return i18n.E("workspace.git_used")
	}
	return nil
}

// Diff returns the staged changes.
func (c *Clone) Diff(ctx context.Context) (string, error) {
	return c.git.Run(ctx, "diff", "--cached", "--no-color", "--no-ext-diff", "--no-textconv")
}

func split(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}
