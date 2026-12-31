package workspace

import (
	"context"
	"regexp"
	"strings"

	"leblanc.io/ravigote/internal/i18n"
)

// Mention marks the commits of the tool. A commit without it was made by
// someone else.
const Mention = "Ravigote: "

var mentionLine = regexp.MustCompile(`(?m)^` + Mention + `(minor|major)\s*$`)

// remote returns the last fetched commit of the working branch, empty if the
// branch does not exist on the remote.
func (c *Clone) remote(ctx context.Context) (string, error) {
	out, err := c.git.Line(ctx, "for-each-ref", "--format=%(objectname)", "refs/remotes/origin/"+c.Branch)
	return out, err
}

// Protect fails if the remote branch holds a commit that the tool did not make.
func (c *Clone) Protect(ctx context.Context) error {
	remote, err := c.remote(ctx)
	if err != nil || remote == "" {
		return err
	}
	out, err := c.git.Run(ctx, "log", "--no-show-signature", "--format=%H%n%B%x00", c.Base+".."+remote)
	if err != nil {
		return err
	}
	for _, commit := range strings.Split(out, "\x00") {
		commit = strings.TrimSpace(commit)
		if commit != "" && !mentionLine.MatchString(commit) {
			return i18n.E("workspace.foreign_commit", c.Branch, commit[:min(10, len(commit))])
		}
	}
	return nil
}

// Stale reports whether the remote branch holds commits that are not merged.
func (c *Clone) Stale(ctx context.Context) (bool, error) {
	remote, err := c.remote(ctx)
	if err != nil || remote == "" {
		return false, err
	}
	count, err := c.git.Line(ctx, "rev-list", "--count", c.Base+".."+remote)
	return count != "0", err
}

// Commit records the staged changes.
func (c *Clone) Commit(ctx context.Context, subject, level string) error {
	_, err := c.git.Run(ctx, "commit", "--quiet", "-m", subject, "-m", Mention+level)
	return err
}

// Push sends the working branch, unless the remote already has the same
// content on top of the current target. It returns the commit now on the
// remote.
func (c *Clone) Push(ctx context.Context) (sha string, pushed bool, err error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return "", false, err
	}
	if remote != "" {
		same, err := c.sameAs(ctx, remote)
		if err != nil {
			return "", false, err
		}
		if same {
			return remote, false, nil
		}
	}
	head, err := c.git.Line(ctx, "rev-parse", "HEAD")
	if err != nil {
		return "", false, err
	}
	// The lease names the commit that Protect inspected; an empty value means
	// that the branch must not exist.
	ref := "refs/heads/" + c.Branch
	_, err = c.git.Run(ctx, "push", "--quiet", "--no-follow-tags", "--recurse-submodules=no",
		"--force-with-lease="+ref+":"+remote, "origin", head+":"+ref)
	return head, err == nil, err
}

func (c *Clone) sameAs(ctx context.Context, remote string) (bool, error) {
	mine, err := c.git.Line(ctx, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return false, err
	}
	theirs, err := c.git.Line(ctx, "rev-parse", remote+"^{tree}")
	if err != nil || mine != theirs {
		return false, err
	}
	base, err := c.git.Line(ctx, "merge-base", c.Base, remote)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil // no common history
	}
	return base == c.Base, nil
}
