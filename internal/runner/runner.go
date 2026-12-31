// Package runner executes the update script and the tests, on the host or in
// a disposable container.
package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"leblanc.io/ravigote/internal/gitx"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/proc"
	"leblanc.io/ravigote/internal/secrets"
)

// Runner executes commands in a clone.
type Runner struct {
	Name       string // project
	Dir        string // clone
	Image      string // empty to run on the host
	Level      string // minor or major
	TokenNames []string
	Log        io.Writer
}

const scriptInContainer = "/ravigote/update.sh"

// Script runs the update script.
func (r Runner) Script(ctx context.Context, path string) error {
	fmt.Fprintf(r.Log, "$ bash %s (MAJ_LEVEL=%s)\n", path, r.Level)
	if r.Image == "" {
		return r.host(ctx, path)
	}
	return r.container(ctx, []string{"--mount", bind(path, scriptInContainer, true)}, scriptInContainer)
}

// Test runs the test command.
func (r Runner) Test(ctx context.Context, command string) error {
	fmt.Fprintf(r.Log, "$ %s\n", command)
	if r.Image == "" {
		return r.host(ctx, "-c", command)
	}
	return r.container(ctx, nil, "-c", command)
}

func (r Runner) host(ctx context.Context, args ...string) error {
	env := append(gitx.CleanEnv(secrets.Sandbox(os.Environ(), r.TokenNames)), "MAJ_LEVEL="+r.Level)
	return proc.Run(ctx, proc.Spec{
		Dir: r.Dir, Env: env, Args: append([]string{"bash"}, args...), Stdout: r.Log, Stderr: r.Log,
	})
}

func (r Runner) container(ctx context.Context, options []string, args ...string) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return i18n.E("runner.docker_missing")
	}
	name := "ravigote-" + rand.Text()
	command := []string{"docker", "run", "--rm", "--init", "--name", name,
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"--security-opt", "no-new-privileges",
		"--env", "MAJ_LEVEL=" + r.Level,
		// The user has no home directory in the image, and the package managers
		// need one. This is not a value of the host.
		"--env", "HOME=/tmp",
		"--mount", bind(r.Dir, "/work", false),
		"--mount", bind(filepath.Join(r.Dir, ".git"), "/work/.git", true),
		"--workdir", "/work",
	}
	command = append(command, options...)
	command = append(command, "--entrypoint", "bash", r.Image)
	command = append(command, args...)

	// Stopping the docker client does not stop the container.
	stop := context.AfterFunc(ctx, func() { remove(name) })
	defer stop()
	err := proc.Run(ctx, proc.Spec{
		Dir: r.Dir, Env: secrets.Sandbox(os.Environ(), r.TokenNames), Args: command, Stdout: r.Log, Stderr: r.Log,
	})
	if ctx.Err() != nil {
		remove(name) // again, in case it was being created
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 125 { // reserved for docker itself
		return i18n.E("runner.docker_failed", r.Image)
	}
	return err
}

func remove(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = proc.Run(ctx, proc.Spec{Args: []string{"docker", "rm", "--force", name}})
}

func bind(source, target string, readOnly bool) string {
	// The value is a CSV record: quote the path, which may hold a comma.
	mount := fmt.Sprintf(`type=bind,"source=%s",target=%s`, source, target)
	if readOnly {
		mount += ",readonly"
	}
	return mount
}
