//go:build linux

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// paneMark is written into the capture by the shell just before it resizes
// the terminal, so the test can tell what was drawn before from what after.
const paneMark = "\x1b]0;gw-resize\x07"

// The real binary in a real terminal, as a pane in Herdr runs it: started at
// 50 by 15 (narrower than the old 80 by 24 minimum) it draws the tree and
// nothing wider than the terminal; resized to 100 by 30 with stty and told
// with SIGWINCH, it draws the layered picture without a restart; two SIGHUPs
// 40 ms apart (what closing a Herdr pane sends) leave the terminal restored
// and the exit code 0. util-linux's script gives it the terminal.
func TestPaneUnderPTY(t *testing.T) {
	scriptBin, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script (util-linux) is not on PATH: this test needs it to run graphwatch in a terminal")
	}
	if testing.Short() {
		t.Skip("-short: the pane test builds the binary and runs it for about 7 seconds")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "graphwatch")
	if out, err := exec.Command(goBin, "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	f := newFakeAPI(t, appendixB("hosted"))
	kf := filepath.Join(dir, "key")
	if err := os.WriteFile(kf, []byte("test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(dir, "capture.raw")
	// A background job of a shell without job control gets /dev/null as its
	// stdin unless told otherwise: </dev/tty gives graphwatch the terminal.
	inner := "stty rows 15 cols 50; " +
		shq(bin) + " --graph " + fxGraph + " --base " + shq(f.URL) + " --api-key-file " + shq(kf) + " --no-bell </dev/tty & pid=$!; " +
		"sleep 3; printf '" + strings.ReplaceAll(strings.ReplaceAll(paneMark, "\x1b", `\033`), "\x07", `\007`) + "'; " +
		"stty rows 30 cols 100; kill -WINCH $pid; sleep 2; " +
		"kill -HUP $pid; sleep 0.04; kill -HUP $pid 2>/dev/null; wait $pid; echo \"EXIT=$?\""
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// If the deadline kills script, its terminal hangs up and the kernel
	// sends graphwatch SIGHUP: nothing is left running either way.
	cmd := exec.CommandContext(ctx, scriptBin, "-qfec", inner, raw)
	cmd.Env = append(cleanEnv(), "TERM=xterm-256color", "COLORTERM=truecolor", "HOME="+dir)
	stdin, err := cmd.StdinPipe() // held open: script ends its session at EOF on its input
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if out, err := cmd.CombinedOutput(); err != nil && ctx.Err() != nil {
		t.Fatalf("script did not finish: %v\n%q", err, out)
	}
	b, err := os.ReadFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	capture := string(b)
	before, after, ok := strings.Cut(capture, paneMark)
	if !ok {
		t.Fatalf("no resize mark in the capture:\n%q", tail(capture, 600))
	}

	// At 50 by 15: the tree, every cell inside the terminal.
	if !strings.Contains(plain(before), "t back to the graph") || !strings.Contains(before, "hold_gate") {
		t.Fatalf("the tree was not drawn at 50x15:\n%q", tail(before, 800))
	}
	if r, c := furthestCell(before); r > 15 || c > 50 {
		t.Fatalf("at 50x15 a cell was drawn at row %d column %d", r, c)
	}
	// After the resize: the layered picture at the new size, no restart.
	if strings.Contains(after, "\x1b[?1049h") {
		t.Fatal("the view restarted after the resize")
	}
	if r, c := furthestCell(after); r > 30 || c <= 50 || c > 100 {
		t.Fatalf("after the resize to 100x30 the furthest cell drawn is row %d column %d", r, c)
	}
	if !strings.Contains(after, "⟨") { // the layered picture's held marker; the tree has none
		t.Fatalf("the layered picture was not drawn after growing to 100x30:\n%q", tail(plain(after), 800))
	}
	if strings.Contains(plain(after), "t back to the graph") {
		t.Fatal("still the tree after growing to 100x30")
	}

	// The SIGHUP: terminal restored, then only plain text, and exit 0.
	i := strings.LastIndex(capture, altOff)
	if i < 0 || i < strings.LastIndex(capture, "\x1b[?1049h") {
		t.Fatalf("the terminal was not restored:\n%q", tail(capture, 400))
	}
	rest := capture[i+len(altOff):]
	if strings.ContainsRune(rest, 0x1b) {
		t.Fatalf("drawn after the restore: %q", rest)
	}
	if !strings.Contains(rest, "EXIT=0") {
		t.Fatalf("exit code: %q", rest)
	}
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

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

var (
	anyCSI = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	spaces = regexp.MustCompile(` +`)
)

// plain is s with its escape sequences as spaces, runs of spaces as one, so
// words drawn cell by cell read as text again.
func plain(s string) string { return spaces.ReplaceAllString(anyCSI.ReplaceAllString(s, " "), " ") }

var cursorTo = regexp.MustCompile(`\x1b\[(\d+);(\d+)H`)

// furthestCell is the largest row and column any cursor move in s reaches.
func furthestCell(s string) (row, col int) {
	for _, m := range cursorTo.FindAllStringSubmatch(s, -1) {
		r, _ := strconv.Atoi(m[1])
		c, _ := strconv.Atoi(m[2])
		row, col = max(row, r), max(col, c)
	}
	return row, col
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
