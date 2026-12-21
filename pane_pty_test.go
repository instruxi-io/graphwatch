//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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
	dir := t.TempDir()
	bin := buildGraphwatch(t, dir)
	f := newFakeAPI(t, appendixB("hosted"))
	kf := filepath.Join(dir, "key")
	if err := os.WriteFile(kf, []byte("test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(dir, "capture.raw")
	status, statusLive := filepath.Join(dir, "status.json"), filepath.Join(dir, "status.live.json")
	// A background job of a shell without job control gets /dev/null as its
	// stdin unless told otherwise: </dev/tty gives graphwatch the terminal.
	inner := "stty rows 15 cols 50; " +
		shq(bin) + " --graph " + fxGraph + " --base " + shq(f.URL) + " --api-key-file " + shq(kf) + " --no-bell --status-file " + shq(status) + " </dev/tty & pid=$!; " +
		"sleep 3; printf '" + strings.ReplaceAll(strings.ReplaceAll(paneMark, "\x1b", `\033`), "\x07", `\007`) + "'; " +
		"stty rows 30 cols 100; kill -WINCH $pid; sleep 2; cp " + shq(status) + " " + shq(statusLive) + "; " +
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
	_, onScreen, _ := strings.Cut(before, "\x1b[?1049h") // script prints its own banner first
	if far, bad := cellsDrawn(onScreen, 50, 15); bad != "" || far < 40 {
		t.Fatalf("at 50x15 the furthest cell drawn is column %d: %s", far, bad)
	}
	// After the resize: the layered picture at the new size, no restart.
	if strings.Contains(after, "\x1b[?1049h") {
		t.Fatal("the view restarted after the resize")
	}
	drawn := after
	if i := strings.LastIndex(after, altOff); i >= 0 { // what follows is the shell's, on the normal screen
		drawn = after[:i]
	}
	if far, bad := cellsDrawn(drawn, 100, 30); bad != "" || far <= 50 {
		t.Fatalf("after the resize to 100x30 the furthest cell drawn is column %d: %s", far, bad)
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

	// The status file: what the plan needed while the viewer ran, and "stopped"
	// once it had gone, so a reader can tell the viewer from a quiet plan.
	readStatus := func(path string) watchSummary {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var s watchSummary
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return s
	}
	live, gone := readStatus(statusLive), readStatus(status)
	if live.State != stateNeedsYou || live.NeedsYou != 4 || live.Running != 1 || live.Done != 1 || live.Total != 8 || live.Graph != fxGraph {
		t.Fatalf("status file while running: %+v", live)
	}
	stoppedAt := gone.UpdatedAt
	gone.UpdatedAt = ""
	if want := (watchSummary{Graph: fxGraph, NeedsYou: 4, Running: 1, Done: 1, Total: 8, State: stateStopped}); gone != want || stoppedAt == "" {
		t.Fatalf("status file after the hang-up: %+v", gone)
	}
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

var (
	anyCSI = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	spaces = regexp.MustCompile(` +`)
)

// plain is s with its escape sequences as spaces, runs of spaces as one, so
// words drawn cell by cell read as text again.
func plain(s string) string { return spaces.ReplaceAllString(anyCSI.ReplaceAllString(s, " "), " ") }

// cellsDrawn plays s as a terminal would, counting every printed rune as one
// cell (as the drawing code does): cursor moves (CSI r;c H) set the position,
// other escape sequences take none, a carriage return and a line feed move as
// they say. It returns the furthest column a rune landed in, and bad, which is
// "" or the first rune that would land outside cols by rows: a line that
// wrapped, or a screen that scrolled.
func cellsDrawn(s string, cols, rows int) (furthest int, bad string) {
	row, col := 1, 1
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == 0x1b && i+1 < len(s) && s[i+1] == '[':
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j >= len(s) {
				return furthest, ""
			}
			if s[j] == 'H' || s[j] == 'f' {
				row, col = 1, 1
				if r, c, ok := strings.Cut(s[i+2:j], ";"); ok || r != "" {
					row, _ = strconv.Atoi(r)
					col, _ = strconv.Atoi(c)
					row, col = max(row, 1), max(col, 1)
				}
			}
			i = j + 1
		case c == 0x1b && i+1 < len(s) && s[i+1] == ']': // OSC, to BEL or ST
			j := i + 2
			for j < len(s) && s[j] != 0x07 && !(s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\') {
				j++
			}
			i = j + 1
		case c == 0x1b:
			i += 2
		case c == '\r':
			col = 1
			i++
		case c == '\n':
			row++
			i++
		case c < 0x20 || c == 0x7f:
			i++
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if col > cols || row > rows {
				return furthest, fmt.Sprintf("%q would land at row %d column %d of a %dx%d terminal", r, row, col, rows, cols)
			}
			furthest = max(furthest, col)
			col++
			i += n
		}
	}
	return furthest, ""
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// The emulator the pane test relies on sees what the cursor-move check could
// not: a word that starts inside the terminal and runs off its edge.
func TestCellsDrawn(t *testing.T) {
	for _, c := range []struct {
		name       string
		in         string
		cols, rows int
		far        int
		bad        bool
	}{
		{"fits", "\x1b[1;1Hab\x1b[2;49Hfi", 50, 15, 50, false},
		{"a word runs past the edge", "\x1b[1;49Hfirst", 50, 15, 50, true},
		{"a row past the bottom", "\x1b[16;1Hx", 50, 15, 0, true},
		{"a line feed past the bottom", "\x1b[15;1Hx\nx", 50, 15, 1, true},
		{"styles and OSC take no cell", "\x1b[1;38;2;1;2;3m\x1b[1;1H\x1b]0;title\x07\x1b[0mhi", 2, 1, 2, false},
		{"a wide line", "\x1b[1;1H" + strings.Repeat("x", 100), 100, 30, 100, false},
		{"one rune too many", "\x1b[1;1H" + strings.Repeat("x", 101), 100, 30, 100, true},
	} {
		far, bad := cellsDrawn(c.in, c.cols, c.rows)
		if far != c.far || (bad != "") != c.bad {
			t.Errorf("%s: furthest %d (want %d), bad %q (want bad %v)", c.name, far, c.far, bad, c.bad)
		}
	}
}
