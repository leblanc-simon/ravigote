// Package proc runs commands without a terminal and stops their whole process
// group when the context ends.
package proc

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"
)

// Grace is the time left to a process between SIGTERM and SIGKILL.
var Grace = 5 * time.Second

// Spec describes a command.
type Spec struct {
	Dir    string
	Env    []string
	Args   []string
	Stdout io.Writer
	Stderr io.Writer
}

// Run executes the command. It returns the context error if the context ended
// before the command.
func Run(ctx context.Context, spec Spec) error {
	cmd := exec.CommandContext(ctx, spec.Args[0], spec.Args[1:]...)
	cmd.Dir, cmd.Env = spec.Dir, spec.Env
	cmd.Stdout, cmd.Stderr = spec.Stdout, spec.Stderr
	// A new session gives the command its own process group and no controlling
	// terminal, so nothing it starts can ask a question.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = Grace
	if err := cmd.Start(); err != nil {
		return err
	}
	err := cmd.Wait()
	// Stop what the command may have left behind.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil // the command succeeded, a background process held its output
	}
	return err
}
