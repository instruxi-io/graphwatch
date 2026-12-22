package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// What a decision prints. The server's answer lists the frontier after it:
// every step that can be claimed now, ready before the decision or not. The
// viewer reads the frontier before and prints the difference as "released",
// or, when it could not read it, the whole list under a label that claims no
// more than it knows.

// frontierStep is a step on a frontier as GET /frontier lists it.
func frontierStep(id, key, title string) map[string]any {
	return map[string]any{"id": id, "key": key, "type": "task", "title": title, "status": "pending"}
}

// answerStep is the same step in the decide answer.
func answerStep(id, key, title string) map[string]any {
	return map[string]any{"node_id": id, "key": key, "title": title, "type": "task"}
}

// decideFake serves gateRoutes (ship-gate n2, roll-prod n7 requiring it) with
// the frontier before the decision (nil: the route is not there, a 404) and
// the server's answer to the decision.
func decideFake(t *testing.T, before any, after []map[string]any) *fakeAPI {
	t.Helper()
	routes := gateRoutes()
	if before != nil {
		routes["/graphs/g1/frontier"] = before
	}
	f := newFakeAPI(t, routes)
	f.posts = map[string]fakeReply{"/graphs/g1/nodes/n2/decide": {200, map[string]any{"success": true, "frontier": after}}}
	return f
}

func beforeFrontier(steps ...map[string]any) fakeEnvelope {
	data := []any{map[string]any{"id": "n2", "key": "ship-gate", "type": "gate", "title": "Ship it?", "status": "active"}}
	for _, s := range steps {
		data = append(data, s)
	}
	return fakeEnvelope{"data": data, "held": []any{}}
}

func TestDecideSaysWhatItReleased(t *testing.T) {
	flaky := func() map[string]any { return frontierStep("n9", "flaky", "Flaky step") }
	flakyA := func() map[string]any { return answerStep("n9", "flaky", "Flaky step") }
	roll := answerStep("n7", "roll-prod", "Roll prod")
	announce := answerStep("n8", "announce", "Tell people")

	for _, tc := range []struct {
		name   string
		before any
		after  []map[string]any
		want   []string // in the output, in order
		never  []string
	}{
		{"a gate that releases a step", beforeFrontier(flaky()), []map[string]any{flakyA(), roll},
			[]string{`ship-gate decided "ship": status`, "released 1:\n  roll-prod  Roll prod\n"},
			[]string{"flaky", "ready to claim now", "nothing"}},
		{"a gate that releases two, in the server's order", beforeFrontier(), []map[string]any{roll, announce},
			[]string{"released 2:\n  roll-prod  Roll prod\n  announce  Tell people\n"},
			[]string{"ready to claim now", "nothing"}},
		{"a gate with no dependents releases none: the step ready already is not listed", beforeFrontier(flaky()), []map[string]any{flakyA()},
			[]string{`ship-gate decided "ship": status`, "nothing new is ready to claim\n"},
			[]string{"released", "flaky", "ready to claim now"}},
		{"nothing is ready after it either", beforeFrontier(), []map[string]any{},
			[]string{"nothing new is ready to claim\n"},
			[]string{"released", "ready to claim now"}},
		{"matched by key when the answer carries no id", beforeFrontier(flaky()),
			[]map[string]any{{"key": "flaky", "title": "Flaky step", "type": "task"}, roll},
			[]string{"released 1:\n  roll-prod  Roll prod\n"},
			[]string{"flaky"}},

		// The frontier before could not be read: the whole list, truthfully labelled.
		{"frontier not served before: the whole list under its own label", nil, []map[string]any{flakyA(), roll},
			[]string{"ready to claim now (2):\n  flaky  Flaky step\n  roll-prod  Roll prod\n"},
			[]string{"released", "nothing new"}},
		{"frontier refused before (a graph in mode graph)", fakeRefusal{409, "graph_not_acyclic"}, []map[string]any{roll},
			[]string{"ready to claim now (1):\n  roll-prod  Roll prod\n"},
			[]string{"released", "nothing new"}},
		{"frontier failing before, and nothing ready after", nil, []map[string]any{},
			[]string{"nothing is ready to claim now\n"},
			[]string{"released", "nothing new", "ready to claim now ("}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := decideFake(t, tc.before, tc.after)
			out, errOut, code := runCLI(t, f, "decide", "g1", "ship-gate", "ship")
			if code != 0 {
				t.Fatalf("code %d: %q\n%s", code, errOut, out)
			}
			at := 0
			for _, want := range tc.want {
				i := strings.Index(out[at:], want)
				if i < 0 {
					t.Fatalf("missing %q (after byte %d):\n%s", want, at, out)
				}
				at += i + len(want)
			}
			for _, never := range tc.never {
				if strings.Contains(out, never) {
					t.Errorf("contains %q:\n%s", never, out)
				}
			}
			// The frontier is read before the write, once.
			var order []string
			for _, r := range f.requests() {
				if strings.Contains(r, "/frontier") || strings.HasPrefix(r, "POST ") {
					order = append(order, r)
				}
			}
			if len(order) != 2 || !strings.HasSuffix(order[0], "/frontier") || !strings.HasPrefix(order[1], "POST ") {
				t.Errorf("requests %v: want one frontier read, then the decision", order)
			}
		})
	}
}

// --json is the server's answer as it came: the whole frontier, ready before
// or not, and no read of the frontier to tell them apart.
func TestDecideJSONIsTheServersAnswer(t *testing.T) {
	after := []map[string]any{answerStep("n9", "flaky", "Flaky step"), answerStep("n7", "roll-prod", "Roll prod")}
	f := decideFake(t, beforeFrontier(frontierStep("n9", "flaky", "Flaky step")), after)
	out, errOut, code := runCLI(t, f, "decide", "g1", "ship-gate", "ship", "--json")
	if code != 0 {
		t.Fatalf("code %d: %q", code, errOut)
	}
	var got struct {
		Node     string           `json:"node"`
		Status   string           `json:"status"`
		Frontier []map[string]any `json:"frontier"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got.Node != "ship-gate" || len(got.Frontier) != 2 || got.Frontier[0]["key"] != "flaky" || got.Frontier[1]["key"] != "roll-prod" {
		t.Errorf("json %+v", got)
	}
	var keys map[string]json.RawMessage
	json.Unmarshal([]byte(out), &keys)
	if len(keys) != 3 {
		t.Errorf("keys %v: the json keeps its three fields", keys)
	}
	if strings.Contains(out, "released") || strings.Contains(out, "ready to claim") {
		t.Errorf("a sentence in the json:\n%s", out)
	}
	for _, r := range f.requests() {
		if strings.Contains(r, "/frontier") {
			t.Errorf("--json read the frontier: %v", f.requests())
		}
	}
}

// The popup's answer line, and attend's, are the same words on one line.
func TestDecideStatusLineSaysWhatItReleased(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before any
		after  []map[string]any
		want   string
		never  string
	}{
		{"released", beforeFrontier(frontierStep("n9", "flaky", "Flaky step")),
			[]map[string]any{answerStep("n9", "flaky", "Flaky step"), answerStep("n7", "roll-prod", "Roll prod")},
			"released 1: · roll-prod  Roll prod", "flaky"},
		{"none", beforeFrontier(frontierStep("n9", "flaky", "Flaky step")), []map[string]any{answerStep("n9", "flaky", "Flaky step")},
			"nothing new is ready to claim", "released"},
		{"frontier not read", nil, []map[string]any{answerStep("n9", "flaky", "Flaky step")},
			"ready to claim now (1): · flaky  Flaky step", "released"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := decideFake(t, tc.before, tc.after)
			c := newClient(f.URL, apiKey("test-key"))
			submit := answerSubmitter(context.Background(), c)
			line := submit(answer{Graph: "g1", Item: inboxEntry{Type: "gate", ID: "n2"}, Action: "ship"})
			if !strings.Contains(line, `ship-gate decided "ship"`) || !strings.Contains(line, tc.want) || strings.Contains(line, tc.never) {
				t.Errorf("status line %q, want %q and not %q", line, tc.want, tc.never)
			}
		})
	}
}
