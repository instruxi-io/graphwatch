package main

import (
	"strings"
	"testing"
)

// decideOutput decides ship-gate against a server answering with the given
// branch object; nil leaves the key out, as a server without branch rules does.
func decideOutput(t *testing.T, branch any, args ...string) string {
	t.Helper()
	routes := gateRoutes()
	routes["/graphs/g1/nodes"] = nodesBefore()
	f := newFakeAPI(t, routes)
	reply := map[string]any{"success": true, "frontier": []map[string]any{{"node_id": "n7", "key": "roll-prod", "title": "Roll prod", "type": "task"}}}
	if branch != nil {
		reply["branch"] = branch
	}
	f.posts = map[string]fakeReply{"/graphs/g1/nodes/n2/decide": {200, reply}}
	out, _, code := runCLI(t, f, append([]string{"decide", "g1", "ship-gate", "ship"}, args...)...)
	if code != 0 {
		t.Fatalf("code %d:\n%s", code, out)
	}
	return out
}

func TestDecidePrintsBranch(t *testing.T) {
	full := map[string]any{"rule": 1, "chosen": []string{"build"}, "closed": []string{"after-build", "build-docs"},
		"left": []map[string]any{{"key": "x", "status": "running"}}}
	out := decideOutput(t, full)
	want := "chose: build\nclosed: after-build, build-docs (not in this run; a reset reopens them)\nnot closed: x (running)\nreleased 1:\n"
	if !strings.Contains(out, want) {
		t.Errorf("missing %q:\n%s", want, out)
	}

	plain := decideOutput(t, nil)
	if empty := decideOutput(t, map[string]any{"rule": 0, "chosen": []string{}, "closed": []string{}, "left": []any{}}); empty != plain {
		t.Errorf("empty lists print something:\n%s\nwant:\n%s", empty, plain)
	}
	if odd := decideOutput(t, "soon"); odd != plain {
		t.Errorf("an unknown shape changes the output:\n%s", odd)
	}

	if js := decideOutput(t, full, "--json"); !strings.Contains(js, `"branch"`) || !strings.Contains(js, `"after-build"`) {
		t.Errorf("json lacks branch:\n%s", js)
	}
	if js := decideOutput(t, nil, "--json"); strings.Contains(js, "branch") {
		t.Errorf("json has a branch the server did not send:\n%s", js)
	}
}

func TestGatesAwaitingDecisionPastCancelled(t *testing.T) {
	nodes := []apiNodeFull{{ID: "a", Type: "task", Status: "cancelled"}, {ID: "g", Type: "gate", Status: "active"}}
	edges := []apiEdge{{FromNodeID: "g", ToNodeID: "a", Type: "requires"}}
	if got := gatesAwaitingDecision(nodes, edges, "requires"); len(got) != 1 {
		t.Errorf("a gate behind a closed step is hidden: %v", got)
	}
}

func TestNodesShowPrintsGateRulesAndClosedBy(t *testing.T) {
	gate := map[string]any{"id": "n1", "key": "choose", "type": "gate", "status": "active", "title": "Which?",
		"data": map[string]any{"options": []string{"approve", "later"}, "proceed": []string{"approve"},
			"branches": []map[string]any{
				{"when": map[string]any{"decision": []string{"approve"}}, "to": []string{"session"}},
				{"else": true, "to": []string{}},
			}}}
	step := map[string]any{"id": "n2", "key": "session", "type": "task", "status": "cancelled", "title": "Session",
		"closed_by": map[string]any{"gate": "choose", "decision": "later"}}
	f := newFakeAPI(t, map[string]any{
		"/graphs/g1/nodes":         []map[string]any{gate, step},
		"/graphs/g1/nodes/n1":      gate,
		"/graphs/g1/nodes/n2":      step,
		"/graphs/g1/nodes/n1/runs": []any{},
		"/graphs/g1/nodes/n2/runs": []any{},
	})
	for key, want := range map[string]string{
		"choose":  "options:     approve | later\nproceed:     approve\nbranches:\n  approve -> session\n  else -> (no step)\n",
		"session": "closed_by:   choose (decision later)\n",
	} {
		out, errOut, code := runCLI(t, f, "nodes", "show", "g1", key)
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("%s: code %d, missing %q:\n%s%s", key, code, want, out, errOut)
		}
	}
	f.onlyReads(t)
}
