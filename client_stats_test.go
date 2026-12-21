package main

import (
	"strings"
	"testing"
	"time"
)

func i64(n int64) *int64     { return &n }
func f64(f float64) *float64 { return &f }
func statsSample() *graphStats {
	return &graphStats{
		byID: map[string]apiNodeStat{
			"context": {NodeID: "context", WaitSeconds: f64(95), RunSeconds: f64(443), Usage: &apiUsage{
				RunsReporting: 2, Input: i64(40), Output: i64(11561), CacheRead: i64(1064739), CacheWrite: i64(34652), Cost: f64(1.3),
				ByModel: map[string]apiModelUsage{"claude-opus-5-5": {Runs: 2}, "claude-sonnet-5-5": {Runs: 1}}}},
			"edits":  {NodeID: "edits", WaitSeconds: f64(4), RunSeconds: f64(61), Usage: &apiUsage{RunsWithoutUsage: 1}},
			"schema": {NodeID: "schema"},
		},
		totals: apiGraphTotals{apiUsage: apiUsage{RunsWithoutUsage: 1, Input: i64(40), Output: i64(11561), CacheRead: i64(1064739), CacheWrite: i64(34652), Cost: f64(1.3)},
			WaitSecondsTotal: f64(99), RunSecondsTotal: f64(504)},
	}
}

func TestStatFormatting(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 950: "950", 1234: "1.23k", 12345: "12.3k", 258000: "258k", 4364975: "4.36M", 297000000: "297M", 2500000000: "2.50B"} {
		if got := fmtTokens(n); got != want {
			t.Errorf("fmtTokens(%d) = %q, want %q", n, got, want)
		}
	}
	if fmtCost(0.4567) != "$0.46" || fmtCost(123.4) != "$123" {
		t.Errorf("fmtCost: %q %q", fmtCost(0.4567), fmtCost(123.4))
	}
	st := statsSample()
	wait, run, tok, cost, model := st.statCells("context")
	if wait != "1m35s" || run != "7m23s" || tok != "1.11M" || cost != "$1.30" || model != "opus+1" {
		t.Errorf("context cells: %q %q %q %q %q", wait, run, tok, cost, model)
	}
	// Runs that reported nothing read "n/r", never 0.
	if _, _, tok, cost, _ := st.statCells("edits"); tok != "n/r" || cost != "" {
		t.Errorf("unreported usage drew %q %q", tok, cost)
	}
	if w, r, tok, _, _ := st.statCells("schema"); w+r+tok != "" {
		t.Error("a node that never ran must draw no figures")
	}
	var none *graphStats
	if w, _, _, _, _ := none.statCells("x"); w != "" || none.totalsLine() != "" {
		t.Error("nil stats must draw nothing")
	}
	line := st.totalsLine()
	for _, want := range []string{"ran 8m24s", "waited 1m39s", "tokens 1.11M (out 11.6k)", "$1.30", "1 run(s) reported no usage"} {
		if !strings.Contains(line, want) {
			t.Errorf("totals line %q is missing %q", line, want)
		}
	}
	if l := (&graphStats{}).totalsLine(); !strings.Contains(l, "tokens not reported") {
		t.Errorf("no usage at all must say so, got %q", l)
	}
}

func TestViewsDrawFigures(t *testing.T) {
	ns, es := treePlan()
	v := newView()
	v.apply(ns, es)
	tree := strings.Join(wfLines(v.treeRows(statsSample(), "plan", 120, time.Now()), false), "\n")
	for _, want := range []string{"ran 8m24s", "tokens", "cost", "model", "7m23s", "1.11M", "$1.30", "opus+1", "n/r"} {
		if !strings.Contains(tree, want) {
			t.Errorf("tree is missing %q:\n%s", want, tree)
		}
	}
	narrow := strings.Join(wfLines(v.treeRows(statsSample(), "plan", 60, time.Now()), false), "\n")
	if strings.Contains(narrow, "opus+1") {
		t.Error("a 60-column tree has no room for the model column")
	}
	tl := wfSample()
	tl.Nodes[0].NodeID = "context"
	wide := strings.Join(wfLines(renderWaterfall(tl, statsSample(), nil, "demo", 140, false), false), "\n")
	for _, want := range []string{"ran 8m24s", "  wall", "   run", " tokens", "  wait", "  cost", " model", "7m23s", "1.11M", "$1.30", "opus+1"} {
		if !strings.Contains(wide, want) {
			t.Errorf("waterfall is missing %q:\n%s", want, wide)
		}
	}
	small := wfLines(renderWaterfall(tl, statsSample(), nil, "demo", 90, false), false)
	if strings.Contains(strings.Join(small, "\n"), "tokens ") && strings.Contains(small[wfHeaderRows-1], "tokens") {
		t.Error("a 90-column waterfall keeps only the wall column")
	}
	for i, l := range append(small, strings.Split(wide, "\n")...) {
		if n := len([]rune(l)); n > 140 {
			t.Errorf("line %d is %d columns wide", i, n)
		}
	}
	if without := strings.Join(wfLines(renderWaterfall(tl, nil, nil, "demo", 140, false), false), "\n"); !strings.Contains(without, "not loaded") {
		t.Error("without stats the view must say the figures are not loaded")
	}
}
