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

// A signal sent to dev alone reaches the child, so the child does not outlive
// dev holding its port.
func TestExecuteForwardingTermPassesOnSignals(t *testing.T) {
	for _, tc := range []struct {
		sig  syscall.Signal
		code int
	}{
		{syscall.SIGTERM, 7},
		{syscall.SIGINT, 8},
	} {
		t.Run(tc.sig.String(), func(t *testing.T) {
			ready := filepath.Join(t.TempDir(), "ready")
			env, argv := helperCommand(t, "await-signal")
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
			if err := syscall.Kill(os.Getpid(), tc.sig); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != tc.code {
					t.Fatalf("err = %v, want the child to exit %d after %s", err, tc.code, tc.sig)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("child still running after %s to dev", tc.sig)
			}
		})
	}
}
