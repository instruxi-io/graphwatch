package main

import (
	"strings"
	"testing"
	"time"
)

func treePlan() ([]apiNode, []apiEdge) {
	mk := func(id, st string) apiNode { return apiNode{ID: id, Key: id, Status: st} }
	ns := []apiNode{mk("contract", "done"), mk("schema", "done"), mk("edits", "done"), mk("attach", "done"), mk("context", "running"),
		mk("ingress", "done"), mk("hooks", "open"), mk("vendor", "open"), mk("canvas", "open"), mk("ui-attach", "open"), mk("tf", "open"), mk("ship", "open")}
	e := func(from, to string) apiEdge { return apiEdge{from, to, "requires"} }
	es := []apiEdge{e("schema", "contract"), e("edits", "schema"), e("attach", "schema"), e("context", "attach"), e("hooks", "edits"), e("hooks", "context"),
		e("vendor", "hooks"), e("canvas", "vendor"), e("ui-attach", "vendor"), e("tf", "context"), e("tf", "ingress"), e("ship", "canvas"), e("ship", "ui-attach"), e("ship", "tf")}
	return ns, es
}

func treeText(t *testing.T, ns []apiNode, es []apiEdge, w int) []string {
	t.Helper()
	v := newView()
	v.apply(ns, es)
	return wfLines(v.treeRows(nil, "plan", w, time.Now()), false)
}

// The whole drawing for a plan with a fork, a merge across a passing rail and
// a three-way fan-in: rails, corners and crossings are pinned on purpose.
func TestTreeDrawsBranchesAndMerges(t *testing.T) {
	ns, es := treePlan()
	got := treeText(t, ns, es, 80)[treeHeaderRows:]
	want := []string{
		"       step 1 · 2/2 done",
		"●      contract      done",
		"│ ●    ingress       done",
		"│ │    step 2 · 1/1 done",
		"● │    schema        done",
		"│ │    step 3 · 2/2 done",
		"├─┼─●  edits         done",
		"● │ │  attach        done",
		"│ │ │  step 4 · 0/1 done",
		"◐ │ │  context       running",
		"│ │ │  step 5 · 0/2 done",
		"├─┼─○  hooks         waiting",
		"○─╯ │  tf            waiting",
		"│   │  step 6 · 0/1 done",
		"│   ○  vendor        waiting",
		"│   │  step 7 · 0/2 done",
		"○───┤  canvas        waiting",
		"○───╯  ui-attach     waiting",
		"│      step 8 · 0/1 done",
		"○      ship          waiting",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("tree drawing changed:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTreeHeaderAndReady(t *testing.T) {
	ns, es := testGraph()
	out := strings.Join(treeText(t, ns, es, 100), "\n")
	for _, want := range []string{"plan  tree  5 nodes", "◎", "ready", "step 1 ·"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if empty := strings.Join(wfLines(renderTree(nil, func(*gnode) stepState { return stepState{} }, nil, treeHead{title: "t"}, 80), false), "\n"); !strings.Contains(empty, "no nodes yet") {
		t.Fatalf("empty graph: %s", empty)
	}
}

// More parallel branches than there are lanes: the extra rails are left out
// and their dependents say so, rather than the drawing running off the edge.
func TestTreeHidesRailsPastTheCap(t *testing.T) {
	var ns []apiNode
	var es []apiEdge
	for i := 0; i < treeMaxLanes+4; i++ {
		id := "p" + string(rune('a'+i))
		ns = append(ns, apiNode{ID: id, Key: id, Status: "done"}, apiNode{ID: "c" + id, Key: "c" + id, Status: "open"})
		es = append(es, apiEdge{"c" + id, id, "requires"})
	}
	lines := treeText(t, ns, es, 120)
	out := strings.Join(lines, "\n")
	if !strings.Contains(out, "+1 not drawn") {
		t.Fatalf("no dependent reports a hidden prerequisite:\n%s", out)
	}
	for i, l := range lines {
		if n := len([]rune(l)); n > 120 {
			t.Errorf("line %d is %d columns, over 120", i, n)
		}
	}
}

func TestTreeControlCharactersAndNarrowWidth(t *testing.T) {
	ns := []apiNode{{ID: "a", Key: "a\x1b[2Jb", Status: "open"}}
	if strings.ContainsRune(strings.Join(treeText(t, ns, nil, 80), "\n"), 0x1b) {
		t.Fatal("a raw escape from the API reached the terminal")
	}
	pns, pes := treePlan()
	for _, l := range treeText(t, pns, pes, 20) { // clamps to the 40-column floor
		if n := len([]rune(l)); n > 40 {
			t.Fatalf("narrow: a line is %d columns", n)
		}
	}
}

func TestTreePaneScrolls(t *testing.T) {
	ns, es := treePlan()
	v := newView()
	v.apply(ns, es)
	p := &treePane{}
	if p.key("down", 5) {
		t.Fatal("a closed pane must not take keys")
	}
	p.setOpen(true)
	for _, k := range []string{"down", "down", "pgdown"} {
		if !p.key(k, 4) {
			t.Fatalf("open pane ignored %q", k)
		}
	}
	if p.key("q", 4) || p.key("t", 4) {
		t.Fatal("q and t are not scroll keys")
	}
	f := p.frame(v, nil, "plan", 80, 12, "keys")
	if !strings.Contains(f, "keys") || strings.Contains(f, "contract") {
		t.Fatal("the frame should carry the footer and be scrolled past the first node")
	}
	if p.scroll != 6 {
		t.Fatalf("scroll %d, want 6", p.scroll)
	}
}
