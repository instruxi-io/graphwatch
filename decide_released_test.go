package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// What a decision prints. The server's answer lists the frontier after it:
// every step that can be claimed now, ready before the decision or not. The
// viewer takes what was claimable before from the nodes it read to find the
// gate (the steps the server draws as looking_for_work) and prints the
// difference as "released", or, when the nodes say nothing of work_state, the
// whole list under a label that claims no more than it knows.
//
// It does not read GET /frontier for that: Lite's answer to a decision lists
// person steps and ignores the token budget, and its GET /frontier leaves the
// first out and is empty over budget, so the two are not the same set. The
// fake serves an empty /frontier throughout, and a test fails if it is read.

// readyStep is a step the nodes list draws as claimable now.
func readyStep(id, key, title string) map[string]any {
	return map[string]any{"id": id, "key": key, "type": "task", "title": title, "status": "active", "work_state": "looking_for_work"}
}

// personStep is a step a person does, ready now: the server's answer to a
// decision lists it, its GET /frontier does not.
func personStep(id, key, title string) map[string]any {
	s := readyStep(id, key, title)
	s["data"] = map[string]any{"performer": "person"}
	s["viewer_can_claim"] = false
	return s
}

// answerStep is the same step in the decide answer.
func answerStep(id, key, title string) map[string]any {
	return map[string]any{"node_id": id, "key": key, "title": title, "type": "task"}
}

// nodesBefore are the nodes before the decision: the gate, ready, roll-prod
// behind it, and the steps given.
func nodesBefore(steps ...map[string]any) []map[string]any {
	out := []map[string]any{
		{"id": "n1", "key": "build", "type": "task", "status": "done", "title": "Build", "work_state": "finished"},
		{"id": "n2", "key": "ship-gate", "type": "gate", "status": "active", "title": "Ship it?", "work_state": "looking_for_work",
			"data": map[string]any{"options": []string{"ship", "hold"}}},
		{"id": "n7", "key": "roll-prod", "type": "task", "status": "pending", "title": "Roll prod", "work_state": "not_yet_available"},
	}
	return append(out, steps...)
}

// nodesWithoutWorkState are the nodes of a server that sends no work_state.
func nodesWithoutWorkState() []map[string]any {
	out := nodesBefore()
	for _, n := range out {
		delete(n, "work_state")
	}
	return out
}

// decideFake serves gateRoutes (ship-gate n2, roll-prod n7 requiring it) with
// the given nodes before the decision, an empty GET /frontier (what an
// over-budget graph answers) and the server's answer to the decision.
func decideFake(t *testing.T, nodes []map[string]any, after []map[string]any) *fakeAPI {
	t.Helper()
	routes := gateRoutes()
	routes["/graphs/g1/nodes"] = nodes
	routes["/graphs/g1/frontier"] = fakeEnvelope{"data": []any{}, "held": []any{}}
	f := newFakeAPI(t, routes)
	f.posts = map[string]fakeReply{"/graphs/g1/nodes/n2/decide": {200, map[string]any{"success": true, "frontier": after}}}
	return f
}

func TestDecideSaysWhatItReleased(t *testing.T) {
	flaky := func() map[string]any { return readyStep("n9", "flaky", "Flaky step") }
	flakyA := func() map[string]any { return answerStep("n9", "flaky", "Flaky step") }
	person := func() map[string]any { return personStep("n10", "review-docs", "Read the docs") }
	personA := func() map[string]any { return answerStep("n10", "review-docs", "Read the docs") }
	roll := answerStep("n7", "roll-prod", "Roll prod")
	announce := answerStep("n8", "announce", "Tell people")

	for _, tc := range []struct {
		name  string
		nodes []map[string]any
		after []map[string]any
		want  []string // in the output, in order
		never []string
	}{
		{"a gate that releases a step", nodesBefore(flaky()), []map[string]any{flakyA(), roll},
			[]string{`ship-gate decided "ship": status`, "released 1:\n  roll-prod  Roll prod\n"},
			[]string{"flaky", "ready to claim now", "nothing"}},
		{"a gate that releases two, in the server's order", nodesBefore(), []map[string]any{roll, announce},
			[]string{"released 2:\n  roll-prod  Roll prod\n  announce  Tell people\n"},
			[]string{"ready to claim now", "nothing"}},
		{"a gate with no dependents releases none: the step ready already is not listed", nodesBefore(flaky()), []map[string]any{flakyA()},
			[]string{`ship-gate decided "ship": status`, "nothing new is ready to claim\n"},
			[]string{"released", "flaky", "ready to claim now"}},
		{"nothing is ready after it either", nodesBefore(), []map[string]any{},
			[]string{"nothing new is ready to claim\n"},
			[]string{"released", "ready to claim now"}},
		{"matched by key when the answer carries no id", nodesBefore(flaky()),
			[]map[string]any{{"key": "flaky", "title": "Flaky step", "type": "task"}, roll},
			[]string{"released 1:\n  roll-prod  Roll prod\n"},
			[]string{"flaky"}},

		// A person step that was ready before: the answer lists it (Lite's lists
		// the whole frontier) and GET /frontier, which is empty here, does not.
		// It was ready before, so the decision did not release it.
		{"a person step ready already is not released", nodesBefore(flaky(), person()),
			[]map[string]any{flakyA(), personA(), roll},
			[]string{"released 1:\n  roll-prod  Roll prod\n"},
			[]string{"review-docs", "flaky", "ready to claim now", "nothing"}},
		{"a person step ready already, and nothing released", nodesBefore(person()), []map[string]any{personA()},
			[]string{"nothing new is ready to claim\n"},
			[]string{"released", "review-docs"}},
		// A step the decision does release, and a person step it releases, are
		// both released.
		{"a new step is listed beside a person step ready already", nodesBefore(person()),
			[]map[string]any{personA(), roll, answerStep("n11", "sign-off", "Sign off")},
			[]string{"released 2:\n  roll-prod  Roll prod\n  sign-off  Sign off\n"},
			[]string{"review-docs"}},

		// The nodes say nothing of work_state: the whole list, truthfully labelled.
		{"no work_state before: the whole list under its own label", nodesWithoutWorkState(), []map[string]any{flakyA(), roll},
			[]string{"ready to claim now (2):\n  flaky  Flaky step\n  roll-prod  Roll prod\n"},
			[]string{"released", "nothing new"}},
		{"no work_state before, and nothing ready after", nodesWithoutWorkState(), []map[string]any{},
			[]string{"nothing is ready to claim now\n"},
			[]string{"released", "nothing new", "ready to claim now ("}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := decideFake(t, tc.nodes, tc.after)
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
			// What was claimable before comes from the nodes read to find the
			// gate, never from GET /frontier, and the decision is sent once.
			posts := 0
			for _, r := range f.requests() {
				if strings.Contains(r, "/frontier") {
					t.Errorf("read the frontier: %v", f.requests())
				}
				if strings.HasPrefix(r, "POST ") {
					posts++
				}
			}
			if posts != 1 {
				t.Errorf("requests %v: want one decision", f.requests())
			}
		})
	}
}

// --json is the server's answer as it came: the whole frontier, ready before
// or not, and nothing to tell them apart.
func TestDecideJSONIsTheServersAnswer(t *testing.T) {
	after := []map[string]any{answerStep("n9", "flaky", "Flaky step"), answerStep("n7", "roll-prod", "Roll prod")}
	f := decideFake(t, nodesBefore(readyStep("n9", "flaky", "Flaky step")), after)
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
		name  string
		nodes []map[string]any
		after []map[string]any
		want  string
		never string
	}{
		{"released", nodesBefore(readyStep("n9", "flaky", "Flaky step")),
			[]map[string]any{answerStep("n9", "flaky", "Flaky step"), answerStep("n7", "roll-prod", "Roll prod")},
			"released 1: · roll-prod  Roll prod", "flaky"},
		{"none", nodesBefore(readyStep("n9", "flaky", "Flaky step")), []map[string]any{answerStep("n9", "flaky", "Flaky step")},
			"nothing new is ready to claim", "released"},
		{"no work_state", nodesWithoutWorkState(), []map[string]any{answerStep("n9", "flaky", "Flaky step")},
			"ready to claim now (1): · flaky  Flaky step", "released"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := decideFake(t, tc.nodes, tc.after)
			c := newClient(f.URL, apiKey("test-key"))
			submit := answerSubmitter(context.Background(), c)
			line := submit(answer{Graph: "g1", Item: inboxEntry{Type: "gate", ID: "n2"}, Action: "ship"})
			if !strings.Contains(line, `ship-gate decided "ship"`) || !strings.Contains(line, tc.want) || strings.Contains(line, tc.never) {
				t.Errorf("status line %q, want %q and not %q", line, tc.want, tc.never)
			}
		})
	}
}
