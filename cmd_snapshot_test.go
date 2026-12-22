package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// readSnapshot runs `graphwatch snapshot --json` against f.
func readSnapshot(t *testing.T, f *fakeAPI, args ...string) (snapshot, string) {
	t.Helper()
	out, errOut, code := runCLI(t, f, append([]string{"snapshot"}, args...)...)
	if code != 0 {
		t.Fatalf("code %d: %s%s", code, out, errOut)
	}
	var s snapshot
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	return s, out
}

func TestSnapshotBothServerShapes(t *testing.T) {
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			routes := appendixB(shape)
			routes["/graphs/"+fxGraph+"/epochs"] = []any{
				map[string]any{"epoch": 1}, map[string]any{"epoch": 2, "current": true}}
			f := newFakeAPI(t, routes)
			s, out := readSnapshot(t, f, fxGraph, "--json")
			f.onlyReads(t)

			if s.Graph != (snapshotGraph{ID: fxGraph, Title: "fx"}) || s.Epoch != 2 {
				t.Errorf("graph %+v epoch %d", s.Graph, s.Epoch)
			}
			got := map[string]string{}
			for _, n := range s.Nodes {
				got[n.Key] = fmt.Sprintf("%s %s %d", n.Kind, n.State, n.Layer)
				if n.Folded != nil {
					t.Errorf("%s folded", n.Key)
				}
			}
			want := map[string]string{
				"prep": "task done 0", "ship_gate": "gate decide 1", "hold_gate": "gate held 0",
				"after_hold": "task waiting 1", "flaky": "task review 0", "capped": "task over_cap 0",
				"later": "gate waiting 1", "work": "task running 0",
			}
			if !reflect.DeepEqual(got, want) { // and no dispatcher-lease
				t.Errorf("nodes %v", got)
			}
			counts := map[string]int{"done": 1, "running": 1, "ready": 0, "waiting": 2, "failed": 0,
				"review": 1, "decide": 1, "held": 1, "over_cap": 1}
			if !reflect.DeepEqual(s.Counts, counts) {
				t.Errorf("counts %v", s.Counts)
			}
			edges := []snapshotEdge{{fxPrep, fxShip}, {fxHold, fxAfter}, {fxWork, fxLater}}
			for _, e := range edges {
				if !slices.Contains(s.Edges, e) {
					t.Errorf("no edge %v in %v", e, s.Edges)
				}
			}
			if len(s.Edges) != len(edges) {
				t.Errorf("edges %v", s.Edges)
			}
			if !strings.Contains(out, `"folded": null`) {
				t.Errorf("folded is not sent as null:\n%s", out)
			}

			// needs_you is what inbox --json prints.
			inbox, _, _ := runCLI(t, f, "inbox", fxGraph, "--json")
			var a, b any
			var whole map[string]json.RawMessage
			json.Unmarshal([]byte(out), &whole)
			json.Unmarshal(whole["needs_you"], &a)
			json.Unmarshal([]byte(inbox), &b)
			if len(s.NeedsYou) != 4 || !reflect.DeepEqual(a, b) {
				t.Errorf("needs_you differs from inbox --json:\n%s\n%s", whole["needs_you"], inbox)
			}
		})
	}
}

// foldPlan is nine finished steps in a chain with two steps after it.
func foldPlan() map[string]any {
	var nodes, edges []any
	add := func(id, status string) {
		nodes = append(nodes, map[string]any{"id": id, "key": "n-" + id, "title": "Step " + id, "type": "task", "status": status})
	}
	for i := 1; i <= 9; i++ {
		add(fmt.Sprint("d", i), "done")
		if i > 1 {
			edges = append(edges, map[string]any{"from_node_id": fmt.Sprint("d", i), "to_node_id": fmt.Sprint("d", i-1), "type": "requires"})
		}
	}
	for _, id := range []string{"a", "b"} {
		add(id, "active")
		edges = append(edges,
			map[string]any{"from_node_id": id, "to_node_id": "d9", "type": "requires"},
			map[string]any{"from_node_id": id, "to_node_id": "d8", "type": "requires"})
	}
	return map[string]any{
		"/graphs/g":        map[string]any{"id": "g", "slug": "s", "name": "Fold"},
		"/graphs/g/review": []any{},
		"/graphs/g/nodes":  nodes,
		"/graphs/g/edges":  edges,
	}
}

func TestSnapshotFoldsAndPlacesAsTheView(t *testing.T) {
	f := newFakeAPI(t, foldPlan())
	s, _ := readSnapshot(t, f, "g", "--json")
	// No frontier and no epochs route: still a snapshot.
	if s.Epoch != 0 || s.Graph.Title != "Fold" || len(s.NeedsYou) != 0 || len(s.Nodes) != 3 {
		t.Fatalf("%+v", s)
	}
	g := s.Nodes[0]
	if g.ID != "group:d1" || g.State != "done" || g.Layer != 0 || g.Folded == nil || g.Folded.Count != 9 || len(g.Folded.Members) != 9 {
		t.Fatalf("group %+v", g)
	}
	if want := []snapshotEdge{{"group:d1", "a"}, {"group:d1", "b"}}; !reflect.DeepEqual(s.Edges, want) {
		t.Errorf("edges %v", s.Edges)
	}
	if s.Counts["done"] != 9 || s.Counts["ready"] != 2 {
		t.Errorf("counts %v", s.Counts)
	}

	// The rows are the ones the layered view draws.
	c := newClient(f.URL, apiKey("k"))
	ns, _ := c.nodes(t.Context(), "g")
	es, _ := c.edges(t.Context(), "g")
	for _, at := range []int{defaultCondense, 0} {
		v := newView()
		v.use(apiGraph{ID: "g"}, at)
		v.apply(ns, es)
		v.frame(160, 60, 0.1)
		s, _ := readSnapshot(t, f, "g", "--condense", fmt.Sprint(at), "--json")
		rows := make([][]string, len(v.rows))
		for _, n := range s.Nodes {
			if n.Order != len(rows[n.Layer]) {
				t.Fatalf("condense %d: order of %+v", at, n)
			}
			rows[n.Layer] = append(rows[n.Layer], n.ID)
		}
		if !reflect.DeepEqual(rows, v.rows) {
			t.Errorf("condense %d: snapshot %v, view %v", at, rows, v.rows)
		}
	}
}

func TestSnapshotUsage(t *testing.T) {
	f := newFakeAPI(t, map[string]any{})
	for args, want := range map[string]int{"snapshot": exitUsage, "snapshot g --limit 2": exitUsage,
		"snapshot g --condense -1": exitUsage, "snapshot nope --json": exitRuntime} {
		if _, errOut, code := runCLI(t, f, strings.Fields(args)...); code != want {
			t.Errorf("%s: code %d %s", args, code, errOut)
		}
	}
}

// The step a loop is cut at is counted as layer 1's prerequisite, so the view
// leaves row 0 empty; a snapshot still starts at 0.
func TestSnapshotLoopStartsAtLayerZero(t *testing.T) {
	var nodes, edges []any
	for i, id := range []string{"a", "b", "c"} {
		nodes = append(nodes, map[string]any{"id": id, "key": id, "type": "task", "status": "active"})
		edges = append(edges, map[string]any{"from_node_id": id, "to_node_id": []string{"b", "c", "a"}[i], "type": "requires"})
	}
	f := newFakeAPI(t, map[string]any{
		"/graphs/g": map[string]any{"id": "g", "slug": "s"}, "/graphs/g/review": []any{},
		"/graphs/g/nodes": nodes, "/graphs/g/edges": edges,
	})
	s, _ := readSnapshot(t, f, "g", "--json")
	var got []int
	for _, n := range s.Nodes {
		got = append(got, n.Layer)
	}
	if !slices.Equal(got, []int{0, 1, 2}) {
		t.Errorf("layers %v", got)
	}
}
