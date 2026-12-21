package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// appendixBView is a view holding the Appendix B plan as hosted serves it,
// with the frontier's held list applied, as the watch view has it after its
// first reads.
func appendixBView(t *testing.T) *view {
	t.Helper()
	routes := appendixB("hosted")
	var ns []apiNode
	var es []apiEdge
	roundTrip(t, routes["/graphs/"+fxGraph+"/nodes"], &ns)
	roundTrip(t, routes["/graphs/"+fxGraph+"/edges"], &es)
	v := newView()
	simulated(v, 15)
	v.apply(ns, es)
	v.setHeld(map[string]string{fxHold: "gate_held", fxFlaky: "needs_review", fxCapped: "over_cap"})
	return v
}

func roundTrip(t *testing.T, in, out any) {
	t.Helper()
	b, err := json.Marshal(in)
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// frameText is a frame as the terminal shows it, colours left out: one line
// per row, each exactly as wide as the frame.
func frameCells(frame string) (lines []string, w, h int) {
	cells, w, h := parseFrame(frame)
	for y := 0; y < h; y++ {
		var b strings.Builder
		for x := 0; x < w; x++ {
			r := cells[y*w+x].r
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		lines = append(lines, b.String())
	}
	return lines, w, h
}

// autoPanes is what the watch view opens in auto at w by h.
func autoPanes(v *view, w, h int) (*waterfallPane, *treePane) {
	wf := &waterfallPane{stats: &statsBox{}, held: v.heldNow}
	tr := &treePane{open: autoLayout(w, h) == "tree"}
	return wf, tr
}

// Small panes are pinned: in auto (the default) a 60 by 20 and a 40 by 12
// terminal draw the tree, and under 40 by 10 one line asks for room. Each
// frame is exactly the terminal's size, so nothing wraps.
func TestSmallPanesGoldenPinned(t *testing.T) {
	var b strings.Builder
	for _, sz := range [][2]int{{60, 20}, {40, 12}, {39, 9}} {
		w, h := sz[0], sz[1]
		v := appendixBView(t)
		wf, tr := autoPanes(v, w, h)
		lines, fw, fh := frameCells(watchFrame(v, wf, tr, nil, "fx", w, h, 1.0/15))
		if fw != w || fh != h {
			t.Fatalf("%dx%d: the frame is %dx%d", w, h, fw, fh)
		}
		fmt.Fprintf(&b, "=== %dx%d (auto: %s) ===\n%s\n", w, h, map[bool]string{true: "too small", false: autoLayout(w, h)}[tooSmall(w, h)], strings.Join(lines, "|\n")+"|")
	}
	checkGolden(t, "small_panes.txt", b.String())
}

// Every layout at every size from the floor up draws a frame of exactly the
// terminal's size (no line can wrap) without panicking, and every size under
// the floor draws the one line.
func TestFramesFitTheTerminal(t *testing.T) {
	for _, layout := range []string{"layers", "mycelium", "waterfall", "tree"} {
		for w := 1; w <= 100; w += 3 {
			for h := 1; h <= 30; h += 2 {
				v := appendixBView(t)
				v.mycelium = layout == "mycelium"
				wf := &waterfallPane{open: layout == "waterfall", stats: &statsBox{}, held: v.heldNow}
				tr := &treePane{open: layout == "tree"}
				f := watchFrame(v, wf, tr, nil, "fx", w, h, 1.0/15)
				lines, fw, fh := frameCells(f)
				if fw != w || fh != h {
					t.Fatalf("%s at %dx%d: the frame is %dx%d", layout, w, h, fw, fh)
				}
				if tooSmall(w, h) != strings.HasPrefix(lines[0], tooSmallText[:min(w, len(tooSmallText))]) {
					t.Fatalf("%s at %dx%d: first line %q", layout, w, h, lines[0])
				}
			}
		}
	}
}

func TestAutoLayoutBySize(t *testing.T) {
	for _, c := range []struct {
		w, h int
		want string
	}{{80, 24, "layers"}, {200, 60, "layers"}, {79, 24, "tree"}, {80, 23, "tree"}, {54, 37, "tree"}, {40, 10, "tree"}} {
		if got := autoLayout(c.w, c.h); got != c.want {
			t.Errorf("%dx%d: %s, want %s", c.w, c.h, got, c.want)
		}
	}
	if !tooSmall(39, 10) || !tooSmall(40, 9) || tooSmall(40, 10) {
		t.Error("the floor is 40 by 10")
	}
}

// stty's answer is used as it is, however small; only an unreadable answer
// falls back (the old code turned anything under 21 by 11 into 100 by 32,
// which then wrapped on the real terminal).
func TestParseSttySize(t *testing.T) {
	if w, h, ok := parseSttySize("15 50\n"); !ok || w != 50 || h != 15 {
		t.Errorf("15 50: %d %d %v", w, h, ok)
	}
	if w, h, ok := parseSttySize("5 12\n"); !ok || w != 12 || h != 5 {
		t.Errorf("5 12: %d %d %v", w, h, ok)
	}
	for _, bad := range []string{"", "0 0", "x 80", "24"} {
		if _, _, ok := parseSttySize(bad); ok {
			t.Errorf("%q read as a size", bad)
		}
	}
}

func TestTinyFrameNeverWider(t *testing.T) {
	for w := 1; w < 60; w++ {
		lines, fw, _ := frameCells(tinyFrame(w, 3))
		if fw != w || len([]rune(lines[0])) != w {
			t.Fatalf("width %d: frame %d wide", w, fw)
		}
	}
	if lines, _, _ := frameCells(tinyFrame(39, 9)); !strings.HasPrefix(lines[0], "needs at least 40 by 10 (now 39x9)") {
		t.Errorf("39x9: %q", lines[0])
	}
}

// The restore leaves every mode a full-screen view could leave on.
func TestAltOffRestoresEverything(t *testing.T) {
	for _, seq := range []string{"\x1b[0m", "\x1b[?25h", "\x1b[?1049l", "\x1b[?1000l", "\x1b[?1006l"} {
		if !strings.Contains(altOff, seq) {
			t.Errorf("altOff lacks %q", seq)
		}
	}
}
