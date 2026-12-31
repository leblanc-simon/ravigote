package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunStopsWholeGroup(t *testing.T) {
	defer func(d time.Duration) { Grace = d }(Grace)
	Grace = 200 * time.Millisecond
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	// The child ignores SIGTERM and outlives its parent.
	err := Run(ctx, Spec{Args: []string{"bash", "-c",
		`(trap "" TERM; echo $BASHPID > "$0.tmp"; mv "$0.tmp" "$0"; while :; do sleep 0.1; done) & wait`, pidFile}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	for i := 0; i < 50; i++ {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process %d still running", pid)
}
