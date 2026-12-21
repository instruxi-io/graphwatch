package main

import (
	"strings"
	"testing"
	"time"
)

func wfT(min int) time.Time {
	return time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC).Add(time.Duration(min) * time.Minute)
}

func wfP(min int) *time.Time { t := wfT(min); return &t }

// A plan worked for ten minutes, left for nine hours, then worked again.
func wfSample() apiTimeline {
	return apiTimeline{
		Now: wfT(560),
		Nodes: []apiTimelineNode{
			{Key: "spec", Status: "done", WorkState: "done", Critical: true, Segments: []apiTimelineSegment{
				{Kind: "queued", From: wfT(0), To: wfP(2)},
				{Kind: "work", Actor: "agent", RunStatus: "succeeded", From: wfT(2), To: wfP(10)},
			}},
			{Key: "approve", Type: "gate", Status: "done", WorkState: "done", Segments: []apiTimelineSegment{
				{Kind: "human", From: wfT(550), To: wfP(552)},
			}},
			{Key: "build", Status: "running", WorkState: "running", Live: true, Critical: true, Segments: []apiTimelineSegment{
				{Kind: "work", Actor: "agent", RunStatus: "failed", From: wfT(552), To: wfP(553)},
				{Kind: "work", Actor: "agent", RunStatus: "running", From: wfT(553)},
			}},
			{Key: "ship", Status: "open", WorkState: "blocked", BlockedBy: []string{"build"}},
		},
		Summary: apiTimelineSummary{From: wfP(0), WallSeconds: 560 * 60, CriticalPathSeconds: 900,
			AgentSeconds: 900, HumanSeconds: 120, QueuedSeconds: 120, Nodes: 4, Started: 3, Finished: 2, Live: 1},
	}
}

func TestWaterfallScaleFoldsIdleStretch(t *testing.T) {
	tl := wfSample()
	sc := newWfScale(tl, 60, false)
	if len(sc.gapCols()) != 1 {
		t.Fatalf("want one folded gap, got %v", sc.gapCols())
	}
	// Twenty minutes of work share 59 columns, so the first ten take about half.
	if got := sc.at(wfT(10)); got < 25 || got > 34 {
		t.Fatalf("end of the first stretch at column %.1f, want about 29", got)
	}
	if got := sc.at(wfT(560)); got < 59.5 {
		t.Fatalf("now at column %.1f, want the right edge", got)
	}
	lin := newWfScale(tl, 60, true)
	if len(lin.gapCols()) != 0 {
		t.Fatal("--linear must not fold")
	}
	if got := lin.at(wfT(10)); got > 2 {
		t.Fatalf("linear: ten minutes of 560 at column %.1f, want about 1", got)
	}
}

func TestWaterfallScaleIsMonotonic(t *testing.T) {
	sc := newWfScale(wfSample(), 40, false)
	prev := -1.0
	for m := 0; m <= 560; m += 5 {
		c := sc.at(wfT(m))
		if c < prev {
			t.Fatalf("column went backwards at minute %d: %.2f after %.2f", m, c, prev)
		}
		prev = c
	}
}

func TestWaterfallRendersRows(t *testing.T) {
	lines := wfLines(renderWaterfall(wfSample(), nil, nil, "demo", 100, false), false)
	out := strings.Join(lines, "\n")
	for _, want := range []string{"demo", "waterfall", "4 nodes", "critical path 15m00s", "idle folded",
		"◆ spec", "◆ build", "waits on build", "░", "█", "▒", "┊"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if len(lines) != wfHeaderRows+4 {
		t.Fatalf("want %d lines, got %d", wfHeaderRows+4, len(lines))
	}
	for i, l := range lines {
		if n := len([]rune(l)); n > 100 {
			t.Errorf("line %d is %d columns wide, over 100", i, n)
		}
		if strings.Contains(l, "\x1b") {
			t.Errorf("line %d has an escape with colour off", i)
		}
	}
	if !strings.Contains(wfLines(renderWaterfall(wfSample(), nil, nil, "demo", 100, false), true)[3], "\x1b[") {
		t.Error("colour on: want SGR sequences")
	}
}

// A one-second run in a nine-hour plan still gets a cell.
func TestWaterfallShortSegmentKeepsACell(t *testing.T) {
	tl := apiTimeline{Now: wfT(540), Nodes: []apiTimelineNode{
		{Key: "long", Segments: []apiTimelineSegment{{Kind: "work", Actor: "human", From: wfT(0), To: wfP(540)}}},
		{Key: "blip", Segments: []apiTimelineSegment{{Kind: "work", Actor: "agent", From: wfT(300), To: func() *time.Time { t := wfT(300).Add(time.Second); return &t }()}}},
	}}
	lines := wfLines(renderWaterfall(tl, nil, nil, "t", 80, true), false)
	if !strings.Contains(lines[wfHeaderRows+1], "█") {
		t.Fatalf("the short run vanished: %q", lines[wfHeaderRows+1])
	}
}

func TestWaterfallEmptyAndControlCharacters(t *testing.T) {
	out := strings.Join(wfLines(renderWaterfall(apiTimeline{}, nil, nil, "t", 80, false), false), "\n")
	if !strings.Contains(out, "nothing on the timeline yet") {
		t.Fatalf("empty timeline: %s", out)
	}
	tl := apiTimeline{Nodes: []apiTimelineNode{{Key: "a\x1b[2Jb", Status: "open"}}}
	if strings.ContainsRune(strings.Join(wfLines(renderWaterfall(tl, nil, nil, "t", 80, false), false), "\n"), 0x1b) {
		t.Fatal("a raw escape from the API reached the terminal")
	}
}

func TestWaterfallWindowScrolls(t *testing.T) {
	rows := renderWaterfall(wfSample(), nil, nil, "demo", 100, false)
	win, scroll := wfWindow(rows, wfHeaderRows+2, 99)
	if len(win) != wfHeaderRows+2 || scroll != 2 {
		t.Fatalf("got %d rows at scroll %d, want %d at 2", len(win), scroll, wfHeaderRows+2)
	}
	if got := strings.TrimSpace(wfLines(win, false)[len(win)-1]); !strings.HasPrefix(got, "ship") {
		t.Fatalf("last row is %q, want ship", got)
	}
	if all, s := wfWindow(rows, 50, 7); len(all) != len(rows) || s != 0 {
		t.Fatal("a window taller than the rows must show them all, unscrolled")
	}
}

func TestWaterfallPaneKeys(t *testing.T) {
	p := &waterfallPane{}
	if p.key("down", 5) {
		t.Fatal("a closed pane must not take keys")
	}
	p.open = true
	for _, k := range []string{"down", "down", "pgdown", "up", "l"} {
		if !p.key(k, 5) {
			t.Fatalf("open pane ignored %q", k)
		}
	}
	if p.scroll != 6 || !p.linear {
		t.Fatalf("scroll %d linear %v, want 6 true", p.scroll, p.linear)
	}
	if p.key("q", 5) || p.key("a", 5) {
		t.Fatal("q and a are not the pane's keys")
	}
	if !p.key("w", 5) || p.open {
		t.Fatal("w must close the pane")
	}
	p.open, p.have, p.tl = true, true, wfSample()
	if f := p.frame("demo", 100, 30, "keys"); !strings.Contains(f, "spec") || !strings.Contains(f, "keys") {
		t.Fatal("frame is missing a row or the footer")
	}
}

func TestWfDur(t *testing.T) {
	for sec, want := range map[float64]string{0: "0s", 4.25: "4.2s", 42: "42s", 754: "12m34s", 3720: "1h02m", 90000: "1d01h"} {
		if got := wfDur(sec); got != want {
			t.Errorf("wfDur(%v) = %q, want %q", sec, got, want)
		}
	}
}
