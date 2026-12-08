//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// SIGTERM sent to dev alone reaches the child, so the child does not outlive
// dev holding its port.
func TestExecuteForwardingTermPassesOnSIGTERM(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	env, argv := helperCommand(t, "await-term")
	env = append(env, "DEV_TEST_READY="+ready)
	done := make(chan error, 1)
	go func() { done <- executeForwardingTerm(env, argv...) }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 7 {
			t.Fatalf("err = %v, want the child to exit 7 after SIGTERM", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child still running after SIGTERM to dev")
	}
}
