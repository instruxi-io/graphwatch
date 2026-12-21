package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Sizes. From fullCols by fullRows up, --layout auto draws the full layouts
// (the layered picture); below that it draws the tree, which reads at any
// width from tinyCols. Under tinyCols by tinyRows nothing is readable, so the
// view draws one line saying so and waits for the terminal to grow. It never
// exits because a terminal is small: a pane in a multiplexer is often half a
// screen wide (Herdr's split gave 54 by 37), and an exit there closes the pane.
const (
	fullCols = 80
	fullRows = 24
	tinyCols = 40
	tinyRows = 10
)

// tooSmallText is the one line drawn under tinyCols by tinyRows.
const tooSmallText = "needs at least 40 by 10"

// termSize is the terminal's size, read with stty so the command needs
// nothing outside the standard library. 100 by 32 only when the size cannot
// be read at all (stdin is not a terminal): a real size, however small, is
// what is drawn into, so a frame never wraps.
func termSize() (int, int) {
	if w, h, ok := termSizeRaw(); ok {
		return w, h
	}
	return 100, 32
}

// termSizeRaw is the terminal's actual size, with no fallback.
func termSizeRaw() (w, h int, ok bool) {
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, false
	}
	return parseSttySize(string(out))
}

// parseSttySize reads stty's "rows cols".
func parseSttySize(out string) (w, h int, ok bool) {
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0, false
	}
	h, errH := strconv.Atoi(f[0])
	w, errW := strconv.Atoi(f[1])
	return w, h, errH == nil && errW == nil && w > 0 && h > 0
}

// tooSmall says whether w by h is under the smallest size anything is drawn at.
func tooSmall(w, h int) bool { return w < tinyCols || h < tinyRows }

// autoLayout is what --layout auto draws at w by h: the layered picture when
// it fits, else the tree.
func autoLayout(w, h int) string {
	if w < fullCols || h < fullRows {
		return "tree"
	}
	return "layers"
}

// tinyFrame is the whole screen under tinyCols by tinyRows: one line, cut to
// the width so it cannot wrap.
func tinyFrame(w, h int) string {
	w, h = max(w, 1), max(h, 1)
	c := newCanvas(w, h)
	msg := tooSmallText
	if long := fmt.Sprintf("%s (now %dx%d)", msg, w, h); utf8.RuneCountInString(long) <= w {
		msg = long
	}
	c.put(0, 0, msg, rgb{250, 200, 80}, false)
	var b strings.Builder
	c.render(&b)
	return b.String()
}

// resizeSignals delivers the terminal's window-change signal (none on
// Windows, where the once-a-second check is all there is). Call stop when done.
func resizeSignals() (ch <-chan os.Signal, stop func()) {
	c := make(chan os.Signal, 1)
	notifyResize(c)
	return c, func() { signal.Stop(c) }
}

// watchTermProblem says why the watch view must not draw, or "" when it may.
// The terminal's size is never a reason: a small one gets the tree, and one
// under tinyCols by tinyRows a line asking for more room until it grows.
func watchTermProblem(stdoutTTY, noColor, dumb bool) string {
	switch {
	case !stdoutTTY:
		return "graphwatch: the watch view draws on a terminal and stdout is not one; use a command such as `graphwatch graphs` for text output"
	case noColor:
		return "graphwatch: the watch view is drawn in colour and cannot run with NO_COLOR or --no-color; use a command such as `graphwatch graphs --no-color`"
	case dumb:
		return "graphwatch: the watch view needs cursor control and TERM=dumb has none; use a command such as `graphwatch graphs`"
	}
	return ""
}
