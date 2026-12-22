package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// stepLook's order: a held entry first, then the statuses with their own
// look, then the server's work_state, and only without one the derivation.
func TestStepLookOrder(t *testing.T) {
	yes := func() bool { return true }
	no := func() bool { return false }
	called := false
	spy := func() bool { called = true; return true }
	for _, c := range []struct {
		name  string
		f     stepFacts
		class string
		word  string
		der   bool
	}{
		{"held gate beats a ready derivation", stepFacts{Type: "gate", Status: "blocked", HeldWhy: "gate_held", Ready: yes}, "held", "held", false},
		{"held gate beats its work_state", stepFacts{Type: "gate", Status: "blocked", WorkState: "not_yet_available", HeldWhy: "gate_held"}, "held", "held", false},
		{"over cap beats running", stepFacts{Type: "task", Status: "running", WorkState: "claimed", HeldWhy: "over_cap"}, "over_cap", "over cap", false},
		{"held for review", stepFacts{Type: "task", Status: "needs_review", HeldWhy: "needs_review"}, "needs_review", "review", false},
		{"an unknown held reason is still held", stepFacts{Type: "task", Status: "active", HeldWhy: "budget", Ready: yes}, "held", "held", false},
		{"status beats work_state", stepFacts{Type: "task", Status: "failed", WorkState: "looking_for_work"}, "failed", "failed", false},
		{"verifying has its own look", stepFacts{Type: "task", Status: "verifying"}, "verifying", "verifying", false},
		{"cancelled", stepFacts{Type: "task", Status: "cancelled"}, "cancelled", "cancelled", false},
		{"work_state beats the derivation", stepFacts{Type: "task", Status: "active", WorkState: "not_yet_available", Ready: yes}, "waiting", "waiting", false},
		{"a gate looking for work is decided", stepFacts{Type: "gate", Status: "active", WorkState: "looking_for_work"}, "decide", "decide", false},
		{"a task looking for work is ready", stepFacts{Type: "task", Status: "active", WorkState: "looking_for_work"}, "ready", "ready", false},
		{"arbitration is review", stepFacts{Type: "task", Status: "active", WorkState: "looking_for_arbitration"}, "needs_review", "review", false},
		{"validation is verifying", stepFacts{Type: "task", Status: "active", WorkState: "looking_for_validation"}, "verifying", "verifying", false},
		{"claimed", stepFacts{Type: "task", Status: "active", WorkState: "claimed"}, "running", "claimed", false},
		{"finished", stepFacts{Type: "task", Status: "active", WorkState: "finished"}, "done", "done", false},
		{"an unknown work_state keeps its word", stepFacts{Type: "task", Status: "active", WorkState: "parked_somewhere"}, "waiting", "parked somewhere", false},
		{"no work_state: a ready gate is decided, worked out here", stepFacts{Type: "gate", Status: "active", Ready: yes}, "decide", "decide", true},
		{"no work_state: ready, worked out here", stepFacts{Type: "task", Status: "pending", Ready: yes}, "ready", "ready", true},
		{"no work_state: waiting, worked out here", stepFacts{Type: "task", Status: "pending", Ready: no}, "waiting", "waiting", true},
	} {
		got := stepLook(c.f)
		if got.Class != c.class || got.Word != c.word || got.Derived != c.der || got.Glyph == "" {
			t.Errorf("%s: got %+v, want class %q word %q derived %v", c.name, got, c.class, c.word, c.der)
		}
	}
	stepLook(stepFacts{Type: "task", Status: "active", WorkState: "claimed", Ready: spy})
	if called {
		t.Error("the derivation ran although the server sent a work_state")
	}
	// The three states a person acts on each have a glyph of their own.
	seen := map[string]string{}
	for _, f := range []stepFacts{{HeldWhy: "gate_held"}, {HeldWhy: "over_cap"}, {Type: "gate", WorkState: "looking_for_work"},
		{Status: "done"}, {Status: "running"}, {Status: "failed"}, {Status: "needs_review"}, {WorkState: "looking_for_work"}, {WorkState: "not_yet_available"}} {
		lk := stepLook(f)
		if other, dup := seen[lk.Glyph]; dup && other != lk.Class {
			t.Errorf("%s and %s share the glyph %s", other, lk.Class, lk.Glyph)
		}
		seen[lk.Glyph] = lk.Class
	}
}

func TestDispatcherText(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		h    *leaseHolder
		want string
	}{
		{nil, "no dispatcher"},
		{&leaseHolder{Host: "box", Until: "2026-12-21T12:03:00Z"}, "dispatcher: box"},
		{&leaseHolder{Host: "box", Until: "2026-12-21T12:03:00.123Z"}, "dispatcher: box"},
		{&leaseHolder{Host: "box", Until: "2026-12-21T11:59:00Z"}, "no dispatcher"},
		{&leaseHolder{Host: "box", Until: "soon"}, "no dispatcher"},
		{&leaseHolder{Until: "2026-12-21T12:03:00Z"}, "no dispatcher"},
	} {
		if got := dispatcherText(c.h, now); got != c.want {
			t.Errorf("%+v: %q, want %q", c.h, got, c.want)
		}
	}
	// A step's own data of another shape is not the lease, and does not fail the list.
	if d := leaseData([]byte(`[1,2]`)); d.DispatcherLease || d.Dispatcher != nil {
		t.Errorf("odd data read as a lease: %+v", d)
	}
	if !isLease("dispatcher-lease", "ops", nodeLeaseData{}) || isLease("dispatcher-lease", "task", nodeLeaseData{}) ||
		!isLease("dispatcher-lease", "", nodeLeaseData{DispatcherLease: true}) || isLease("deploy", "ops", nodeLeaseData{}) {
		t.Error("isLease")
	}
}

// appendixBTimeline is the fixture's timeline, as both servers send it
// (with work_state on each row); the hosted service also keeps the lease.
func appendixBTimeline() map[string]any {
	row := func(id, key, typ, status, ws string, blocked ...string) map[string]any {
		return map[string]any{"node_id": id, "key": key, "type": typ, "status": status, "work_state": ws, "blocked_by": blocked}
	}
	leaseRow := row(fxLease, "dispatcher-lease", "ops", "done", "finished")
	leaseRow["ended_at"] = "2026-12-21T10:00:05Z"
	leaseRow["segments"] = []any{map[string]any{"kind": "work", "actor": "agent", "run_status": "succeeded", "seconds": 5}}
	return map[string]any{"graph_id": fxGraph, "epoch": 1, "now": time.Now().UTC().Format(time.RFC3339),
		// The hosted service counts every live node, the lease included: 9
		// nodes, of which prep and the lease have ended, the lease has a run of
		// its own, and capped and work are live.
		"summary": map[string]any{"nodes": 9, "started": 4, "finished": 2, "live": 2},
		"nodes": []any{
			row(fxPrep, "prep", "task", "done", "finished"),
			row(fxHold, "hold_gate", "gate", "blocked", "not_yet_available"),
			row(fxFlaky, "flaky", "task", "needs_review", "looking_for_arbitration"),
			row(fxCapped, "capped", "task", "running", "claimed"),
			row(fxWork, "work", "task", "running", "claimed"),
			row(fxShip, "ship_gate", "gate", "active", "looking_for_work"),
			row(fxAfter, "after_hold", "task", "active", "not_yet_available", "hold_gate"),
			row(fxLater, "later", "gate", "active", "not_yet_available", "work"),
			leaseRow,
		}}
}

// lineWith is the first line of out that contains every word, or "".
func lineWith(out string, words ...string) string {
	for _, l := range strings.Split(out, "\n") {
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(l, w)
		}
		if ok {
			return l
		}
	}
	return ""
}

// The plan's done-when for WP0.4, on the fake server shaped like each
// server: the held gate reads "held" in every layout, the gate ready to
// decide says decide, the step over its cap says over cap, and the lease is
// gone from nodes, tree and the picture, which name its holder instead.
// Lite sends no work_state, so ready and waiting are worked out here and the
// views say so; hosted sends it, so they do not.
func TestAppendixBDrawsWhatTheServerSays(t *testing.T) {
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			routes := appendixB(shape)
			routes["/graphs/"+fxGraph+"/timeline"] = appendixBTimeline()
			routes["/graphs"] = []any{routes["/graphs/"+fxGraph]}
			f := newFakeAPI(t, routes)

			out, _, code := runCLI(t, f, "nodes", fxGraph, "--no-color")
			if code != 0 || strings.Contains(out, "dispatcher-lease") {
				t.Errorf("nodes (code %d) lists the lease:\n%s", code, out)
			}
			wantWS := map[string]string{"lite": "-", "hosted": "not_yet_available"}[shape]
			if l := lineWith(out, "hold_gate"); !strings.Contains(l, " "+wantWS+" ") {
				t.Errorf("nodes work state for hold_gate %q, want %q", l, wantWS)
			}

			tree, terr, code := runCLI(t, f, "tree", "--no-color", "--cols", "140", fxGraph)
			if code != 0 {
				t.Fatalf("tree code %d: %s", code, terr)
			}
			for key, word := range map[string]string{"hold_gate": "held", "ship_gate": "decide", "capped": "over cap",
				"flaky": "review", "work": "running", "after_hold": "waiting", "later": "waiting", "prep": "done"} {
				if l := lineWith(tree, " "+key+" "); !strings.Contains(l, " "+word) {
					t.Errorf("tree: %s should read %q: %q", key, word, l)
				}
			}
			if strings.Contains(tree, "dispatcher-lease") || !strings.Contains(tree, "dispatcher: fixture-host") || !strings.Contains(tree, "8 nodes  1 done") {
				t.Errorf("tree header or lease:\n%s", tree)
			}
			if got := strings.Contains(tree, derivedNote); got != (shape == "lite") {
				t.Errorf("tree says worked out here: %v on %s:\n%s", got, shape, tree)
			}

			wf, _, code := runCLI(t, f, "waterfall", fxGraph, "--no-color", "--width", "120")
			if code != 0 || strings.Contains(wf, "dispatcher-lease") {
				t.Errorf("waterfall (code %d):\n%s", code, wf)
			}
			for key, word := range map[string]string{"hold_gate": "held", "ship_gate": "decide", "capped": "over cap"} {
				if l := lineWith(wf, " "+key+" "); !strings.Contains(l, " "+word+" ") {
					t.Errorf("waterfall: %s should read %q: %q", key, word, l)
				}
			}
			// The title row counts the rows below it: the lease is out of the
			// service's counts as it is out of the rows.
			if l := lineWith(wf, "waterfall"); !strings.Contains(l, "waterfall  8 nodes  3 started  1 finished  2 live") {
				t.Errorf("waterfall title row: %q", l)
			}

			// The watch view, from the same reads it makes: the nodes and edges,
			// and the needs-you read whose held list the picture draws.
			c := newClient(f.URL, apiKey("test-key"))
			ns, err := c.nodes(context.Background(), fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			es, err := c.edges(context.Background(), fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			read, err := collectInbox(context.Background(), c, fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			for _, myc := range []bool{false, true} {
				v := newView()
				v.title, v.mycelium = "fx", myc
				v.apply(ns, es)
				v.setHeld(read.HeldBy)
				term := newVT(120, 30)
				term.write(v.frame(120, 30, 0.1))
				pic := vtText(term)
				name := map[bool]string{false: "layers", true: "mycelium"}[myc]
				if !strings.Contains(pic, "held") || !strings.Contains(pic, "◫") || !strings.Contains(pic, "decide") || !strings.Contains(pic, "over cap") {
					t.Errorf("%s: the held gate, the gate to decide or the step over its cap is not named:\n%s", name, pic)
				}
				if !myc && (!strings.Contains(pic, "hold_gate held") || !strings.Contains(pic, "ship_gate decide")) {
					t.Errorf("layers labels:\n%s", pic)
				}
				if strings.Contains(pic, "dispatcher-lease") || !strings.Contains(firstLines(pic, 1), "dispatcher: fixture-host") {
					t.Errorf("%s: lease drawn, or its holder not in the header:\n%s", name, pic)
				}
				// The plain header counts what the picture draws.
				for _, want := range []string{"● 1 done", "◐ 1 running", "◎ 0 ready", "○ 2 waiting", "◈ 1 needs_review", "◇ 1 decide", "◫ 1 held", "▲ 1 over cap"} {
					if !strings.Contains(pic, want) {
						t.Errorf("%s: header lacks %q:\n%s", name, want, firstLines(pic, 3))
					}
				}
				if got := strings.Contains(pic, derivedNote); got != (shape == "lite") {
					t.Errorf("%s says worked out here: %v on %s", name, got, shape)
				}
				if v.hasLease != true || len(v.nodes) != 8 {
					t.Errorf("%s: lease %v, %d steps", name, v.hasLease, len(v.nodes))
				}
			}
			f.onlyReads(t)
		})
	}
}

// Without a held list (an older server, or none read yet) nothing is drawn
// held: the gate decided "no" falls back to what its status and work_state
// say, as before.
func TestNoHeldListDrawsNothingHeld(t *testing.T) {
	v := newView()
	ns := []apiNode{{ID: "p", Key: "prep", Type: "task", Status: "done"}, {ID: "g", Key: "gate", Type: "gate", Status: "blocked"}}
	es := []apiEdge{{FromNodeID: "g", ToNodeID: "p", Type: "requires"}}
	v.apply(ns, es)
	if s := v.state(v.nodes["g"]); s.Class != "decide" || !s.Derived {
		t.Errorf("no held list: %+v", s)
	}
	v.setHeld(map[string]string{"g": "gate_held"})
	if s := v.state(v.nodes["g"]); s.Class != "held" {
		t.Errorf("held list: %+v", s)
	}
	// A lease whose holder lapsed is still not a step, and nobody holds the plan.
	v.apply(append(ns, apiNode{ID: "l", Key: leaseKey, Type: "ops", Status: "done",
		Data: nodeLeaseData{DispatcherLease: true, Dispatcher: &leaseHolder{Host: "old", Until: "2020-01-01T00:00:00Z"}}}), es)
	if _, drawn := v.nodes["l"]; drawn || !strings.Contains(stripANSI(v.frame(100, 30, 0.1)), "no dispatcher") {
		t.Error("a lapsed lease is drawn, or the header names a holder")
	}
}

// The tables: "-" for figures the server did not send.
func TestTablesDashForAbsentFigures(t *testing.T) {
	routes := appendixB("lite")
	routes["/graphs/"+fxGraph+"/epochs"] = []any{
		map[string]any{"epoch": 1, "current": false, "started_at": "2026-12-20T10:00:00Z", "ended_at": "2026-12-20T11:00:00Z",
			"start_reason": "created", "stats": map[string]any{"nodes": 8, "done": 8, "failed": 0}},
		map[string]any{"epoch": 2, "current": true, "started_at": "2026-12-21T10:00:00Z", "start_reason": "loop_completion", "stats": nil},
	}
	routes["/graphs/"+fxGraph+"/summary"] = map[string]any{"by_status": map[string]any{"active": 3, "blocked": 1, "done": 1, "needs_review": 1, "running": 2}}
	routes["/graphs/"+fxGraph+"/stats"] = map[string]any{}
	routes["/graphs"] = []any{routes["/graphs/"+fxGraph]}
	f := newFakeAPI(t, routes)
	out, _, code := runCLI(t, f, "epochs", fxGraph, "--no-color")
	if code != 0 {
		t.Fatalf("epochs code %d", code)
	}
	if l := lineWith(out, "2 *"); !strings.Contains(strings.Join(strings.Fields(l), " "), "(current) - - - loop_completion") {
		t.Errorf("current epoch with no figures: %q\n%s", l, out)
	}
	if l := lineWith(out, "created"); !strings.Contains(strings.Join(strings.Fields(l), " "), " 8 8 0 created") {
		t.Errorf("ended epoch: %q", l)
	}
	out, gerr, code := runCLI(t, f, "graphs", "show", fxGraph, "--no-color")
	if code != 0 || !strings.Contains(lineWith(out, "nodes "), "8 (from the summary)") || !strings.Contains(lineWith(out, "edges "), "-") {
		t.Errorf("graphs show (code %d):\n%s%s", code, out, gerr)
	}
	routes["/graphs/"+fxGraph] = map[string]any{"id": fxGraph, "slug": "fx", "node_count": 12, "edge_count": 3}
	out, _, _ = runCLI(t, f, "graphs", "show", fxGraph, "--no-color")
	if l := lineWith(out, "nodes "); !strings.HasSuffix(strings.TrimSpace(l), "12") {
		t.Errorf("a row's own count is printed as sent: %q", l)
	}
}

// The fixture as a person sees it on Graph Watch Lite (no work_state), pinned:
// the layered view, the mycelium view and the tree, 120x30.
func TestAppendixBGoldenPinned(t *testing.T) {
	routes := appendixB("lite")
	f := newFakeAPI(t, routes)
	c := newClient(f.URL, apiKey("test-key"))
	ns, _ := c.nodes(context.Background(), fxGraph)
	es, _ := c.edges(context.Background(), fxGraph)
	read, err := collectInbox(context.Background(), c, fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, myc := range []bool{false, true} {
		v := newView()
		v.title, v.mycelium = "fx", myc
		simulated(v, 15)
		v.apply(ns, es)
		v.setHeld(read.HeldBy)
		for _, vn := range v.vis {
			vn.heat = 0 // no flare: the frame a settled plan shows
		}
		term := newVT(120, 30)
		term.write(v.frame(120, 30, 0.1))
		b.WriteString(map[bool]string{false: "=== layers ===\n", true: "=== mycelium ===\n"}[myc])
		b.WriteString(vtText(term))
	}
	v := newView()
	v.apply(ns, es)
	v.setHeld(read.HeldBy)
	b.WriteString("=== tree ===\n")
	b.WriteString(strings.Join(wfLines(v.treeRows(nil, "fx", 120, time.Now()), false), "\n") + "\n")
	checkGolden(t, "appendix_b.txt", b.String())
}

// On a narrower screen the plain header drops its zero counts before it cuts
// off a count a person acts on.
func TestPlainHeaderKeepsWhatNeedsYou(t *testing.T) {
	f := newFakeAPI(t, appendixB("lite"))
	c := newClient(f.URL, apiKey("test-key"))
	ns, _ := c.nodes(context.Background(), fxGraph)
	es, _ := c.edges(context.Background(), fxGraph)
	read, err := collectInbox(context.Background(), c, fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	v := newView()
	v.apply(ns, es)
	v.setHeld(read.HeldBy)
	term := newVT(100, 30)
	term.write(v.frame(100, 30, 0.1))
	head := strings.Split(vtText(term), "\n")[1]
	if !strings.Contains(head, "▲ 1 over cap") || !strings.Contains(head, "◫ 1 held") || strings.Contains(head, "◉ 0 failed") {
		t.Errorf("plain header at 100 columns: %q", head)
	}
}

// The marker ⟨ ⟩ and the panel's HELD line follow the same list as the glyph:
// the gate held by its decision and the step over its cap are held, as the
// step waiting on review is, and the gate ready to decide is not.
func TestHeldMarkerFollowsTheHeldList(t *testing.T) {
	f := newFakeAPI(t, appendixB("lite"))
	c := newClient(f.URL, apiKey("test-key"))
	ns, _ := c.nodes(context.Background(), fxGraph)
	es, _ := c.edges(context.Background(), fxGraph)
	read, err := collectInbox(context.Background(), c, fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	v := newView()
	v.title = "fx"
	v.apply(ns, es)
	v.insp = newInspector()
	draw := func() string {
		term := newVT(120, 30)
		term.write(v.frame(120, 30, 0.1))
		return vtText(term)
	}
	// No held list read yet: the status alone marks the step waiting on review.
	pic := draw()
	if got := strings.Count(pic, "⟨"); got != 1 || !strings.Contains(pic, "⟨◈⟩") {
		t.Errorf("before the held list: %d markers, want only the review step's:\n%s", got, pic)
	}
	v.setHeld(read.HeldBy)
	pic = draw()
	for _, glyph := range []string{"◈", "◫", "▲"} { // review, held by its decision, over cap
		if !strings.Contains(pic, "⟨"+glyph+"⟩") {
			t.Errorf("no marker round %s:\n%s", glyph, pic)
		}
	}
	if got := strings.Count(pic, "⟨"); got != 3 { // not the gate to decide, the running step or the done one
		t.Errorf("%d markers, want 3:\n%s", got, pic)
	}
	// The panel says HELD for the selected step that is on the list, though
	// the node the panel fetched says only "blocked".
	for key, id := range map[string]string{"hold_gate": fxHold, "capped": fxCapped, "ship_gate": fxShip} {
		in := v.insp
		in.mu.Lock()
		in.sel, in.open = id, true
		in.cache[id] = &inspEntry{st: inspState{Node: apiNodeFull{Key: key, Status: "active"}}, at: time.Now()}
		in.mu.Unlock()
		panel := draw()
		if got := strings.Contains(panel, "HELD"); got != (key != "ship_gate") {
			t.Errorf("%s: panel says HELD %v:\n%s", key, got, panel)
		}
	}
}

// The watch view hands the picture the held list from the needs-you read it
// already makes, through the callback watchLoop installs: a step is drawn held
// once that read has run, and not before.
func TestWatchNeedsReadGivesThePictureTheHeldList(t *testing.T) {
	f := newFakeAPI(t, appendixB("lite"))
	c := newClient(f.URL, apiKey("test-key"))
	ns, _ := c.nodes(context.Background(), fxGraph)
	es, _ := c.edges(context.Background(), fxGraph)
	v := newView()
	v.title = "fx"
	v.apply(ns, es)
	if lk := v.state(v.nodes[fxHold]); lk.Class == "held" {
		t.Fatalf("held before any read: %+v", lk)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	onRead := watchNeedsRead(v, nil)
	got := make(chan struct{}, 1)
	startNeeds(ctx, c, fxGraph, &needsYou{}, nil, nil, func(r inboxRead) {
		onRead(r)
		select {
		case got <- struct{}{}:
		default:
		}
	})
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the needs-you read never arrived")
	}
	v.mu.Lock()
	lk, capped := v.state(v.nodes[fxHold]), v.state(v.nodes[fxCapped])
	v.mu.Unlock()
	if lk.Class != "held" || capped.Class != "over_cap" {
		t.Errorf("after the read: hold_gate %+v, capped %+v", lk, capped)
	}
	if h := v.heldNow(); h[fxHold] != "gate_held" || h[fxCapped] != "over_cap" {
		t.Errorf("the pane's held list: %v", h)
	}
}

// AGENTS.md rule 2: where a server sends no work_state the view says that
// ready and waiting were worked out here. The tree says it in its first row,
// so a pane narrower than the whole row still shows the start of the note: the
// header is cut at the edge, never a whole part dropped.
func TestTreeDerivedNoteSurvivesNarrowWidths(t *testing.T) {
	routes := appendixB("lite")
	routes["/graphs/"+fxGraph+"/timeline"] = appendixBTimeline()
	routes["/graphs"] = []any{routes["/graphs/"+fxGraph]}
	f := newFakeAPI(t, routes)
	header := func(cols string) string {
		out, errOut, code := runCLI(t, f, "tree", "--no-color", "--cols", cols, fxGraph)
		if code != 0 {
			t.Fatalf("tree --cols %s: code %d: %s", cols, code, errOut)
		}
		return strings.TrimRight(strings.SplitN(out, "\n", 2)[0], " ")
	}
	full := header("300")
	at := strings.Index(full, "· ready/waiting")
	if at < 0 {
		t.Fatalf("the full header does not carry the note:\n%s", full)
	}
	for w := 60; w <= 139; w++ {
		row := header(fmt.Sprint(w))
		if !strings.HasPrefix(full, row) {
			t.Fatalf("at %d columns the header is not the full header cut at the edge:\n|%s|\n|%s|", w, row, full)
		}
		// Past the note's first words the row has to show them.
		if w >= len(full[:at])+len("· ready/waiting") && !strings.Contains(row, "· ready/waiting") {
			t.Errorf("at %d columns the note that states were worked out here is gone:\n|%s|", w, row)
		}
	}
}
