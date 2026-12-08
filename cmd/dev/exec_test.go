package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
)

// TestHelperProcess is the child process for the execute tests, not a test.
func TestHelperProcess(_ *testing.T) {
	switch os.Getenv("DEV_TEST_HELPER") {
	case "":
		return
	case "exit3":
		os.Exit(3)
	case "await-signal":
		received := make(chan os.Signal, 1)
		signal.Notify(received, os.Interrupt, syscall.SIGTERM)
		if err := os.WriteFile(os.Getenv("DEV_TEST_READY"), nil, 0o600); err != nil {
			os.Exit(2)
		}
		if <-received == os.Interrupt {
			os.Exit(8)
		}
		os.Exit(7)
	}
	os.Exit(2)
}

func helperCommand(t *testing.T, mode string) (env, argv []string) {
	t.Helper()
	return []string{"DEV_TEST_HELPER=" + mode}, []string{os.Args[0], "-test.run=^TestHelperProcess$"}
}

// dev exits with the child's status, so the child's status must come back.
func TestExecuteForwardingTermReturnsChildStatus(t *testing.T) {
	env, argv := helperCommand(t, "exit3")
	err := executeForwardingTerm(env, argv...)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("err = %v, want exit status 3", err)
	}
}
