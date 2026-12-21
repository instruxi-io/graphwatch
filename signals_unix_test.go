//go:build !windows

package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// buildGraphwatch builds the binary under test into dir and returns its path.
func buildGraphwatch(t *testing.T, dir string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	bin := filepath.Join(dir, "graphwatch")
	if out, err := exec.Command(goBin, "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// cleanEnv is this process's environment without what would change how
// graphwatch finds a server or draws.
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "NO_COLOR", k == "TERM", k == "COLORTERM", k == "HOME",
			strings.HasPrefix(k, "GRAPH_"), strings.HasPrefix(k, "ENFORCER_"):
			continue
		}
		out = append(out, kv)
	}
	return out
}

func TestStopSignalsFor(t *testing.T) {
	has := func(sigs []os.Signal, want os.Signal) bool {
		for _, s := range sigs {
			if s == want {
				return true
			}
		}
		return false
	}
	if s := stopSignalsFor(false); !has(s, syscall.SIGHUP) || !has(s, syscall.SIGTERM) || !has(s, os.Interrupt) {
		t.Fatalf("stop signals %v: want interrupt, SIGTERM and SIGHUP", s)
	}
	if s := stopSignalsFor(true); has(s, syscall.SIGHUP) || !has(s, syscall.SIGTERM) || !has(s, os.Interrupt) {
		t.Fatalf("stop signals with SIGHUP ignored %v: want interrupt and SIGTERM, not SIGHUP", s)
	}
}

// A command started with SIGHUP ignored (nohup, or a shell's trap with an empty command) outlives its
// terminal: Go turns an ignored signal back on when a program subscribes to it,
// so the binary must not subscribe. The same command with SIGHUP not ignored
// stops on it, which is what closing a pane needs: the test would pass for a
// binary that ignored everything without that second half.
func TestSIGHUPIgnoredStaysIgnored(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: this test builds the binary")
	}
	dir := t.TempDir()
	bin := buildGraphwatch(t, dir)
	kf := filepath.Join(dir, "key")
	if err := os.WriteFile(kf, []byte("test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A server that takes the connection and never answers: tail waits on it
	// for as long as the test needs, and nothing leaves this machine.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	args := []string{bin, "tail", "somegraph", "--base", "http://" + ln.Addr().String(), "--api-key-file", kf}

	start := func(ignoreHup bool) (*exec.Cmd, <-chan struct{}) {
		t.Helper()
		var cmd *exec.Cmd
		if ignoreHup { // an ignored signal stays ignored across exec
			cmd = exec.Command("sh", append([]string{"-c", `trap '' HUP; exec "$0" "$@"`}, args...)...)
		} else {
			cmd = exec.Command(args[0], args[1:]...)
		}
		cmd.Env = append(cleanEnv(), "HOME="+dir)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		t.Cleanup(func() { cmd.Process.Kill(); <-done })
		time.Sleep(500 * time.Millisecond) // past start-up: the signal handlers are in place
		return cmd, done
	}

	cmd, done := start(true)
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("tail exited on SIGHUP although it was started with SIGHUP ignored")
	case <-time.After(time.Second):
	}
	// It still stops the ordinary way.
	cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("tail did not stop on SIGTERM")
	}

	cmd, done = start(false)
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("tail did not stop on SIGHUP")
	}
}
