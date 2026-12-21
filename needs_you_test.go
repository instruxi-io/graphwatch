package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The Appendix B plan of the Graph Watch Lite / Herdr plan (2026-12-21), as
// two servers answer it. It holds at once: ship_gate (a gate ready to decide),
// hold_gate (a gate decided outside its proceed list, so it holds the work
// behind it), flaky (failed three times: rejections_exhausted), capped (over
// its cap while running: node_over_cap) and later (a gate waiting on running
// work). Four things need a person. The ids are Lite's, which share their
// first eight characters, as they do on a real Lite core.
const (
	fxGraph    = "01a298f4-fce0-7000-9cc5-b6c8d2d839d3"
	fxPrep     = "01a298f4-fd5a-7000-8a1e-4d3c2b1a0f9e"
	fxShip     = "01a298f4-fd8b-7000-87ea-e3f0811421bc"
	fxHold     = "01a298f4-fdbf-7000-9779-0f1d69ebbf0e"
	fxAfter    = "01a298f4-fe09-7000-a5a5-42baa15a740e"
	fxFlaky    = "01a298f4-fe4a-7000-aa10-e770b8bce8ec"
	fxCapped   = "01a298f4-fe7b-7000-827c-93b33d07db85"
	fxLater    = "01a298f4-feb0-7000-9d2e-1f0a9b8c7d6e"
	fxWork     = "01a298f4-fee1-7000-8c4f-2e1d0c9b8a7f"
	fxCapRun   = "01a298f5-04ac-7000-8bb9-a6d0c7aabe0f"
	fxFlakyRun = "01a298f5-0380-7000-af4e-9b22b444b551"
	fxLease    = "01a298f5-1a2b-7000-9c3d-4e5f60718293"
)

// appendixB returns the routes for the fixture shaped like one server's
// answers: "lite" (review rows carry actions, title, reason and run_id; the
// frontier sends data and held) or "hosted" (review rows carry none of
// those; the frontier also sends waiting).
func appendixB(shape string) map[string]any {
	ts := time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339)
	shipGate := map[string]any{"id": fxShip, "key": "ship_gate", "type": "gate", "title": "Ship it?", "status": "active",
		"data": map[string]any{"decision": "Ship the release?", "options": []string{"ship", "hold"}, "proceed": []string{"ship"}}}
	holdGate := map[string]any{"id": fxHold, "key": "hold_gate", "type": "gate", "title": "Budget ok?", "status": "blocked",
		"data": map[string]any{"decision": "Is the budget ok?", "options": []string{"yes", "no"}, "proceed": []string{"yes"}}}
	held := []map[string]any{
		{"node_id": fxHold, "key": "hold_gate", "why": "gate_held"},
		{"node_id": fxFlaky, "key": "flaky", "why": "needs_review"},
		{"node_id": fxCapped, "key": "capped", "why": "over_cap"},
	}
	var review []map[string]any
	frontier := fakeEnvelope{"data": []any{shipGate}, "held": held}
	switch shape {
	case "lite":
		review = []map[string]any{
			{"id": "rejections_exhausted:" + fxFlaky + ":1", "kind": "rejections_exhausted", "graph_id": fxGraph,
				"node_id": fxFlaky, "node_key": "flaky", "run_id": fxFlakyRun, "created_at": ts, "actions": []string{"retry"},
				"reason": "the node is in needs_review; attempt 3 failed; latest verdict: skipped not_succeeded",
				"title":  `"Flaky step" is stopped until a person answers. Try it again, or approve the work?`},
			{"id": "node_over_cap:" + fxCapRun, "kind": "node_over_cap", "graph_id": fxGraph,
				"node_id": fxCapped, "node_key": "capped", "run_id": fxCapRun, "created_at": ts, "actions": []string{"continue", "split"},
				"reason": "over cap: max_turns 1 exceeded: 2 turns; attempt 1 is stopped until you answer",
				"title":  `"Long step" went over its cap. Raise the cap and let it continue, or stop here?`,
				"over_cap": map[string]any{"reason": "max_turns 1 exceeded: 2 turns", "caps": map[string]any{"max_turns": 1},
					"usage": map[string]any{"turns": 2, "input_tokens": 10, "output_tokens": 5}}},
		}
	case "hosted":
		review = []map[string]any{
			{"id": "held:" + fxFlaky + ":1", "kind": "rejections_exhausted", "graph_id": fxGraph,
				"node_id": fxFlaky, "node_key": "flaky", "created_at": ts,
				"rejections": map[string]any{"epoch": 1, "rejections": 3, "max_rejections": 3}},
			{"id": "cap:" + fxCapRun, "kind": "node_over_cap", "graph_id": fxGraph,
				"node_id": fxCapped, "node_key": "capped", "created_at": ts,
				"over_cap": map[string]any{"reason": "max_turns 1 exceeded: 2 turns", "caps": map[string]any{"max_turns": 1},
					"usage": map[string]any{"turns": 2, "input_tokens": 10, "output_tokens": 5}}},
		}
		frontier["waiting"] = []any{}
	default:
		panic(shape)
	}
	// The dispatcher's lease, listed like a node on both servers (WP0.4: it
	// is never drawn as a step). Hosted rows carry work_state; Lite v0.1.18's
	// do not.
	lease := map[string]any{"id": fxLease, "key": "dispatcher-lease", "type": "ops", "status": "done", "title": "graph-dispatch lease",
		"data": map[string]any{"dispatcher_lease": true, "dispatcher": map[string]any{"owner": "graph-dispatch", "host": "fixture-host",
			"pid": 4242, "nonce": "abc", "until": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}}}
	rows := []map[string]any{
		{"id": fxPrep, "key": "prep", "type": "task", "status": "done", "work_state": "finished"},
		shipGate, holdGate,
		{"id": fxAfter, "key": "after_hold", "type": "task", "status": "active", "work_state": "not_yet_available"},
		{"id": fxFlaky, "key": "flaky", "type": "task", "status": "needs_review", "work_state": "looking_for_arbitration"},
		{"id": fxCapped, "key": "capped", "type": "task", "status": "running", "work_state": "claimed"},
		{"id": fxLater, "key": "later", "type": "gate", "status": "active", "work_state": "not_yet_available"},
		{"id": fxWork, "key": "work", "type": "task", "status": "running", "work_state": "claimed"},
	}
	if shape == "hosted" {
		shipGate["work_state"], holdGate["work_state"], lease["work_state"] = "looking_for_work", "not_yet_available", "finished"
	}
	nodes := []any{}
	for _, n := range append(rows, lease) {
		if shape == "lite" {
			c := map[string]any{}
			for k, v := range n {
				if k != "work_state" {
					c[k] = v
				}
			}
			n = c
		}
		nodes = append(nodes, n)
	}
	return map[string]any{
		"/graphs/" + fxGraph:                      map[string]any{"id": fxGraph, "slug": "fx", "dependency_edge_type": "requires"},
		"/graphs/" + fxGraph + "/review":          review,
		"/graphs/" + fxGraph + "/frontier":        frontier,
		"/graphs/" + fxGraph + "/nodes/" + fxHold: holdGate,
		"/graphs/" + fxGraph + "/summary": map[string]any{"by_work_state": map[string]any{
			"claimed": 2, "finished": 1, "looking_for_arbitration": 1, "looking_for_validation": 0, "looking_for_work": 1, "not_yet_available": 3}},
		"/graphs/" + fxGraph + "/nodes": nodes,
		"/graphs/" + fxGraph + "/edges": []any{
			map[string]any{"from_node_id": fxShip, "to_node_id": fxPrep, "type": "requires"},
			map[string]any{"from_node_id": fxAfter, "to_node_id": fxHold, "type": "requires"},
			map[string]any{"from_node_id": fxLater, "to_node_id": fxWork, "type": "requires"},
		},
	}
}

// What each item must offer, by node key, on each server: a Lite row's own
// actions (only retry resolves the exhausted step now), a hosted row's from
// the kind table, and decide on both gates.
var appendixBWant = map[string]map[string]string{
	"lite":   {"flaky": "retry", "capped": "continue|split", "ship_gate": "decide", "hold_gate": "decide"},
	"hosted": {"flaky": "retry|approve", "capped": "continue|split", "ship_gate": "decide", "hold_gate": "decide"},
}

func TestNeedsYouAppendixBListsFour(t *testing.T) {
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			f := newFakeAPI(t, appendixB(shape))
			c := newClient(f.URL, apiKey("test-key"))
			read, err := collectInbox(context.Background(), c, fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			if read.Local || read.Held != 3 || read.Review != 2 || len(read.Entries) != 4 {
				t.Fatalf("read: local %v held %d review %d entries %d: %+v", read.Local, read.Held, read.Review, len(read.Entries), read.Entries)
			}
			got := map[string]string{}
			for _, e := range read.Entries {
				got[e.Node] = entryActions(e)
			}
			for key, want := range appendixBWant[shape] {
				if got[key] != want {
					t.Errorf("%s offers %q, want %q", key, got[key], want)
				}
			}
			var hold inboxEntry
			for _, e := range read.Entries {
				if e.Node == "hold_gate" {
					hold = e
				}
			}
			if hold.Type != "gate" || hold.Why != "gate_held" || strings.Join(hold.Options, "|") != "yes|no" || hold.ID != fxHold {
				t.Errorf("held gate %+v", hold)
			}

			// The inbox table: four rows, the held gate among them, nothing
			// worked out locally, and only reads.
			out, _, code := runCLI(t, f, "inbox", fxGraph, "--no-color")
			if code != 0 {
				t.Fatalf("inbox code %d:\n%s", code, out)
			}
			for _, want := range []string{"hold_gate", "held by its decision", "yes | no", "continue|split", appendixBWant[shape]["flaky"] + "\n"} {
				if !strings.Contains(out, want) {
					t.Errorf("inbox missing %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "worked out locally") || strings.Contains(out, "later") {
				t.Errorf("inbox:\n%s", out)
			}
			jout, _, _ := runCLI(t, f, "inbox", fxGraph, "--json")
			var entries []inboxEntry
			if err := json.Unmarshal([]byte(jout), &entries); err != nil || len(entries) != 4 {
				t.Fatalf("json (%v):\n%s", err, jout)
			}

			// attend numbers the same four.
			attendIn = strings.NewReader("")
			t.Cleanup(func() { attendIn = nil })
			aout, _, _ := runCLI(t, f, "attend", fxGraph)
			if !strings.Contains(aout, "4 need you") || !strings.Contains(aout, "4  gate held by its decision") {
				t.Errorf("attend:\n%s", aout)
			}
			f.onlyReads(t)

			// The watch view: the badge and the panel say four; the header
			// counts the three held entries and the two review rows.
			n := &needsYou{}
			n.update(read)
			ov := &overlays{}
			ov.refresh(context.Background(), c, fxGraph)
			ov.needs(read)
			v := newView()
			v.title, v.ov = "fx", ov
			v.ask = &asker{needs: n}
			frame := v.frame(160, 30, 0.1)
			if !strings.Contains(frame, "needs you: 4") {
				t.Errorf("badge:\n%s", frame)
			}
			l := headerLine(ov.snapshot(), 400)
			if !strings.HasPrefix(strings.SplitN(l, "│", 2)[0], "3 held") || !strings.Contains(l, "2 to review") {
				t.Errorf("header %q", l)
			}
			if strings.Contains(l, "looking for validation") {
				t.Errorf("a zero count is shown: %q", l)
			}
			panel := askLines(askState{mode: askPanel}, n.items, 200)
			if !strings.Contains(panel[0], "needs you: 4") || len(panel) != 5 {
				t.Errorf("panel %q", panel)
			}
		})
	}
}

// A held step whose review item the queue does not list is still shown, as
// held, with nothing to pick and a pointer to the app.
func TestNeedsYouHeldWithoutReviewRow(t *testing.T) {
	routes := appendixB("hosted")
	routes["/graphs/"+fxGraph+"/review"] = []any{}
	f := newFakeAPI(t, routes)
	read, err := collectInbox(context.Background(), newClient(f.URL, apiKey("k")), fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Entries) != 4 {
		t.Fatalf("entries %+v", read.Entries)
	}
	for _, e := range read.Entries[2:] {
		if e.Type != "held" || entryActions(e) != "in the app" || choicesFor(e) != nil {
			t.Errorf("held entry %+v", e)
		}
	}
	s, eff := startAnswer(askState{}, read.Entries[2])
	if s.mode != askClosed || !strings.Contains(eff.say, inAppNote) {
		t.Errorf("answering a held step: %+v %+v", s, eff)
	}
}

// A server that sends no held list (the frontier route not served, or served
// without held) gets today's derivation, using the graph's own dependency
// edge type, and the list says it was worked out locally.
func TestNeedsYouFallbackWorksOutGatesLocally(t *testing.T) {
	routes := map[string]any{
		"/graphs/g1":        map[string]any{"id": "g1", "dependency_edge_type": "depends_on"},
		"/graphs/g1/review": []any{},
		"/graphs/g1/nodes": []any{
			map[string]any{"id": "p", "key": "prep", "type": "task", "status": "done"},
			map[string]any{"id": "w", "key": "work", "type": "task", "status": "running"},
			map[string]any{"id": "a", "key": "ready_gate", "type": "gate", "status": "active"},
			map[string]any{"id": "b", "key": "waiting_gate", "type": "gate", "status": "active"},
		},
		"/graphs/g1/edges": []any{
			map[string]any{"from_node_id": "a", "to_node_id": "p", "type": "depends_on"},
			map[string]any{"from_node_id": "b", "to_node_id": "w", "type": "depends_on"},
			// An edge of another type is not a dependency on this graph.
			map[string]any{"from_node_id": "a", "to_node_id": "w", "type": "requires"},
		},
	}
	for name, fr := range map[string]any{
		"route not served": fakeRefusal{404, "route_not_supported"},
		"no held list":     fakeEnvelope{"data": []any{}},
	} {
		t.Run(name, func(t *testing.T) {
			routes["/graphs/g1/frontier"] = fr
			f := newFakeAPI(t, routes)
			read, err := collectInbox(context.Background(), newClient(f.URL, apiKey("k")), "g1")
			if err != nil {
				t.Fatal(err)
			}
			if !read.Local || read.Held != -1 || len(read.Entries) != 1 || read.Entries[0].Node != "ready_gate" {
				t.Fatalf("read %+v", read)
			}
			out, _, code := runCLI(t, f, "inbox", "g1", "--no-color")
			if code != 0 || !strings.Contains(out, "worked out locally") || strings.Contains(out, "waiting_gate") {
				t.Errorf("code %d:\n%s", code, out)
			}
			ov := &overlays{}
			ov.needs(read)
			if st := ov.snapshot(); st.Held != nil || strings.Contains(headerLine(st, 400), "held") {
				t.Errorf("a held count shown without a held list: %+v", st)
			}
		})
	}
	// An empty held list is the server saying nothing is held: not a fallback.
	routes["/graphs/g1/frontier"] = fakeEnvelope{"data": []any{}, "held": []any{}}
	f := newFakeAPI(t, routes)
	read, err := collectInbox(context.Background(), newClient(f.URL, apiKey("k")), "g1")
	if err != nil || read.Local || read.Held != 0 || len(read.Entries) != 0 {
		t.Fatalf("empty held list: %+v %v", read, err)
	}
}

// A graph whose mode is "graph" has no frontier: both servers answer
// GET /frontier with 409 graph_not_acyclic. Its review queue and gates can
// still be read, so every view falls back to the local list and says why;
// before this, inbox, attend and review failed on such a graph and the watch
// view's badge and review count vanished without a word.
func TestNeedsYouFallbackOnGraphNotAcyclic(t *testing.T) {
	for name, fr := range map[string]any{
		"lite":   fakeRaw{409, `{"error":"graph_not_acyclic"}`},
		"hosted": fakeRefusal{409, "graph_not_acyclic"},
	} {
		t.Run(name, func(t *testing.T) {
			routes := map[string]any{
				"/graphs/g1": map[string]any{"id": "g1", "slug": "g", "mode": "graph", "dependency_edge_type": "requires"},
				"/graphs/g1/review": []any{
					map[string]any{"id": "rejections_exhausted:n1:1", "kind": "rejections_exhausted", "graph_id": "g1",
						"node_id": "n1", "node_key": "flaky", "created_at": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
						"actions": []string{"retry"}},
				},
				"/graphs/g1/frontier": fr,
				"/graphs/g1/nodes": []any{
					map[string]any{"id": "n1", "key": "flaky", "type": "task", "status": "needs_review"},
					map[string]any{"id": "n2", "key": "ship_gate", "type": "gate", "status": "active",
						"data": map[string]any{"options": []string{"y", "n"}}},
				},
				"/graphs/g1/edges": []any{},
				"/graphs/g1/summary": map[string]any{"by_work_state": map[string]any{
					"finished": 1, "looking_for_work": 1}},
			}
			f := newFakeAPI(t, routes)
			c := newClient(f.URL, apiKey("k"))
			read, err := collectInbox(context.Background(), c, "g1")
			if err != nil {
				t.Fatal(err)
			}
			if !read.Local || read.LocalWhy != localNotDag || read.Held != -1 || read.Review != 1 || len(read.Entries) != 2 {
				t.Fatalf("read %+v", read)
			}

			out, errOut, code := runCLI(t, f, "inbox", "g1", "--no-color")
			if code != 0 || !strings.Contains(out, "flaky") || !strings.Contains(out, "ship_gate") ||
				!strings.Contains(out, "worked out locally: this graph is not a dag") {
				t.Errorf("inbox code %d:\n%s%s", code, out, errOut)
			}
			out, errOut, code = runCLI(t, f, "review", "g1", "--no-color")
			if code != 0 || !strings.Contains(out, "rejections_exhausted") || !strings.Contains(out, "ship_gate") ||
				!strings.Contains(out, "worked out locally") {
				t.Errorf("review code %d:\n%s%s", code, out, errOut)
			}
			attendIn = strings.NewReader("")
			t.Cleanup(func() { attendIn = nil })
			out, errOut, code = runCLI(t, f, "attend", "g1")
			if code != 0 || !strings.Contains(out, "2 need you (worked out locally: this graph is not a dag") {
				t.Errorf("attend code %d:\n%s%s", code, out, errOut)
			}
			f.onlyReads(t)

			// The watch view reads it through startNeeds, which drops an error
			// without a sound: the badge and the review count must be there.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			n := &needsYou{}
			ov := &overlays{}
			got := make(chan struct{}, 1)
			startNeeds(ctx, c, "g1", n, nil, nil, func(r inboxRead) {
				ov.needs(r)
				select {
				case got <- struct{}{}:
				default:
				}
			})
			select {
			case <-got:
			case <-time.After(5 * time.Second):
				t.Fatal("the watch read never arrived: the 409 was dropped")
			}
			items, known := n.snapshot()
			if !known || len(items) != 2 || !n.isLocal() {
				t.Errorf("needs %+v known %v local %v", items, known, n.isLocal())
			}
			ov.refresh(ctx, c, "g1")
			l := headerLine(ov.snapshot(), 400)
			if !strings.Contains(l, "1 to review") || strings.Contains(l, "held") {
				t.Errorf("header %q", l)
			}
			v := newView()
			v.title, v.ov = "g", ov
			v.ask = &asker{needs: n}
			if frame := v.frame(160, 30, 0.1); !strings.Contains(frame, "needs you: 2") {
				t.Errorf("badge:\n%s", frame)
			}
		})
	}
}

// Only the frontier's "this graph is not a dag" answer is a reason to fall
// back. Any other refusal, or a server that is down, is still an error: a
// quiet fallback there would hide a held gate behind a guess.
func TestNeedsYouOtherFrontierErrorsStayErrors(t *testing.T) {
	for name, fr := range map[string]any{
		"another conflict": fakeRefusal{409, "something_else"},
		"server error":     fakeRefusal{500, "internal"},
		"forbidden":        fakeRefusal{403, "forbidden"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeAPI(t, map[string]any{
				"/graphs/g1/review":   []any{},
				"/graphs/g1/frontier": fr,
			})
			if _, err := collectInbox(context.Background(), newClient(f.URL, apiKey("k")), "g1"); err == nil {
				t.Fatal("a frontier error was swallowed")
			}
		})
	}
}

// A review item of a kind graphwatch does not know, with no actions on its
// row, offers nothing: no guessed approve or reject.
func TestUnknownKindOffersNothing(t *testing.T) {
	it := apiReviewItem{ID: "x:1", Kind: "brand_new_kind", NodeKey: "n"}
	if a := actionsFor(it); a != nil {
		t.Fatalf("actions %v", a)
	}
	e := reviewEntry(it, nil)
	if c := choicesFor(e); len(c) != 0 {
		t.Errorf("choices %v", c)
	}
	if entryActions(e) != "in the app" {
		t.Errorf("cell %q", entryActions(e))
	}
	if _, eff := startAnswer(askState{}, e); !strings.Contains(eff.say, inAppNote) {
		t.Errorf("say %q", eff.say)
	}
	// The row's own actions win over the table; with no list at all the table
	// answers (an empty list does not: actions_rule_test.go).
	it.Kind = "rejections_exhausted"
	if a := actionsFor(it); strings.Join(a, "|") != "retry|approve" {
		t.Errorf("table %v", a)
	}
	it.Actions = []string{"retry"}
	if a := actionsFor(it); strings.Join(a, "|") != "retry" {
		t.Errorf("row %v", a)
	}
}

// Every view asks one question for "open": the inbox, the review command, the
// header and the inspector all use apiReviewItem.open.
func TestOpenReviewIsOneTest(t *testing.T) {
	for state, want := range map[string]bool{"": true, "open": true, "pending": true, "resolved": false, "Dismissed": false, "closed": false, "done": false} {
		if got := (apiReviewItem{State: state}).open(); got != want {
			t.Errorf("open(%q) = %v", state, got)
		}
	}
}

// attend re-reads on a stream event, never on a keepalive.
func TestAttendIgnoresKeepalives(t *testing.T) {
	wake := make(chan struct{}, 1)
	fn := wakeOn(wake)
	fn(sseEvent{Event: ":"})
	select {
	case <-wake:
		t.Fatal("a keepalive woke attend")
	default:
	}
	fn(sseEvent{Event: "node.updated", ID: "3@s"})
	fn(sseEvent{Event: "run.completed", ID: "4@s"})
	select {
	case <-wake:
	default:
		t.Fatal("an event did not wake attend")
	}
}
