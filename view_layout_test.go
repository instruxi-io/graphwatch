package main

import (
	"reflect"
	"strings"
	"testing"
)

// Switching layouts mid-watch must redraw the same graph, not a stale cache.
func TestSwitchLayoutsInPlace(t *testing.T) {
	v := newView()
	v.apply(testGraph())
	layers := v.frame(100, 32, 0.1)
	v.setMycelium(true)
	if !v.isMycelium() {
		t.Fatal("setMycelium(true) did not switch")
	}
	radial := v.frame(100, 32, 0.1)
	if radial == layers {
		t.Fatal("the mycelium frame is the layered frame: the layout did not change")
	}
	if v.myc.x == nil {
		t.Fatal("the mycelium layout was not computed after the switch")
	}
	v.setMycelium(false)
	back := v.frame(100, 32, 0.1)
	if v.rows == nil {
		t.Fatal("the layered rows were not rebuilt after switching back")
	}
	if !strings.Contains(back, "\x1b[") || v.isMycelium() {
		t.Fatal("switching back did not draw the layered view")
	}
	gen := v.gen
	v.setMycelium(false) // already layered: nothing to redo
	if v.gen != gen {
		t.Fatal("a no-op switch must not invalidate the layout")
	}
}

func TestTabIsAKey(t *testing.T) {
	if got := parseKeys([]byte("\tm")); !reflect.DeepEqual(got, []string{"tab", "m"}) {
		t.Fatalf("parseKeys = %v, want [tab m]", got)
	}
}

func TestTabCyclesEveryLayout(t *testing.T) {
	seen := []string{"layers"}
	for cur := nextLayout("layers"); cur != "layers"; cur = nextLayout(cur) {
		seen = append(seen, cur)
		if len(seen) > 8 {
			t.Fatal("the cycle never returns to layers")
		}
	}
	if !reflect.DeepEqual(seen, []string{"layers", "mycelium", "waterfall", "tree"}) {
		t.Fatalf("cycle = %v", seen)
	}
	v, wf, tr := newView(), &waterfallPane{}, &treePane{}
	if layoutNow(v, wf, tr) != "layers" {
		t.Fatal("a fresh view is layered")
	}
	tr.setOpen(true)
	if layoutNow(v, wf, tr) != "tree" {
		t.Fatal("an open tree pane is the layout showing")
	}
}
