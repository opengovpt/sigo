//go:build unix

package main

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// Closing sigod's window sends SIGHUP: sigod ends as it does on Ctrl-C, signing out of SIGO, and is not killed.
func TestClosingTheWindowEndsSigod(t *testing.T) {
	ctx, stop := untilAskedToEnd(context.Background())
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("SIGHUP did not end sigod")
	}
}

// Started under nohup, sigod goes on when its terminal closes, as any program does. The test runs itself
// under nohup, and that copy tells by how it exits whether SIGHUP ended it.
func TestNohupKeepsSigodRunning(t *testing.T) {
	if os.Getenv("SIGOD_TEST_UNDER_NOHUP") != "" {
		ctx, stop := untilAskedToEnd(context.Background())
		defer stop()
		syscall.Kill(os.Getpid(), syscall.SIGHUP)
		select {
		case <-ctx.Done():
			os.Exit(3)
		case <-time.After(300 * time.Millisecond):
			os.Exit(0)
		}
	}
	nohup, err := exec.LookPath("nohup")
	if err != nil {
		t.Skip("no nohup on this computer")
	}
	cmd := exec.Command(nohup, os.Args[0], "-test.run=^TestNohupKeepsSigodRunning$")
	cmd.Env = append(os.Environ(), "SIGOD_TEST_UNDER_NOHUP=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("SIGHUP ended a sigod started under nohup: %v\n%s", err, out)
	}
}
