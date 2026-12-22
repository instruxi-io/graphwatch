package main

import (
	"context"
	"strings"
	"testing"
)

// What a person types to raise a limit, in attend and the watch view.
func TestLeadingRaise(t *testing.T) {
	i := func(n int64) *int64 { return &n }
	f := func(x float64) *float64 { return &x }
	for _, tc := range []struct {
		name  string
		kind  string
		words string
		want  raise
		rest  string
		err   string
	}{
		{"turns", kindOverCap, "120", raise{MaxTurns: i(120)}, "", ""},
		{"dollars", kindOverCap, "$10", raise{MaxUSD: f(10)}, "", ""},
		{"both", kindOverCap, "120 $2.5", raise{MaxTurns: i(120), MaxUSD: f(2.5)}, "", ""},
		{"either order", kindOverCap, "$2.5 120", raise{MaxTurns: i(120), MaxUSD: f(2.5)}, "", ""},
		{"named", kindOverCap, "turns=7 usd=1", raise{MaxTurns: i(7), MaxUSD: f(1)}, "", ""},
		{"the rest is the note", kindOverCap, "8 only for this step", raise{MaxTurns: i(8)}, "only for this step", ""},
		{"a number after the cap is the note's", kindOverCap, "8 2 more tries", raise{MaxTurns: i(8)}, "2 more tries", ""},
		{"no cap", kindOverCap, "because it is slow", raise{}, "because it is slow", ""},
		{"nothing", kindOverCap, "", raise{}, "", ""},
		{"turns not whole", kindOverCap, "1.5", raise{}, "", `--max-turns wants a whole number of turns, got "1.5"`},
		{"turns zero is the server's sentence", kindOverCap, "0", raise{}, "", needCapSentence},
		{"dollars zero is the server's sentence", kindOverCap, "$0", raise{}, "", needCapSentence},
		{"bare dollar sign", kindOverCap, "$", raise{}, "", `--max-usd wants a dollar amount, got "$"`},
		{"tokens", kindOverBudget, "500000", raise{TokenBudget: i(500000)}, "", ""},
		{"tokens and a note", kindOverBudget, "tokens=900 more room", raise{TokenBudget: i(900)}, "more room", ""},
		{"a step's $ is not a budget", kindOverBudget, "$5", raise{}, "$5", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, rest, err := leadingRaise(tc.kind, strings.Fields(tc.words))
			if (err == nil) != (tc.err == "") || (err != nil && err.Error() != tc.err) {
				t.Fatalf("error %v, want %q", err, tc.err)
			}
			if got.String() != tc.want.String() || strings.Join(rest, " ") != tc.rest {
				t.Errorf("raise %q rest %q, want %q and %q", got, rest, tc.want, tc.rest)
			}
		})
	}
}

// Appendix B plus a hosted undecided route, as attend and the watch view list
// it: 1 flaky, 2 capped, 3 the route (review rows first), then the two gates.
func routeFake(t *testing.T) *fakeAPI {
	t.Helper()
	routes := appendixB("hosted")
	rows := routes["/graphs/"+fxGraph+"/review"].([]map[string]any)
	routes["/graphs/"+fxGraph+"/review"] = append(rows, map[string]any{"id": "route:" + fxWork, "kind": "route_undecided",
		"node_id": fxWork, "node_key": "work", "graph_id": fxGraph})
	f := newFakeAPI(t, routes)
	f.posts = map[string]fakeReply{}
	for _, item := range []string{"cap:" + fxCapRun, "route:" + fxWork} {
		f.posts["/graphs/"+fxGraph+"/review/"+item+"/resolve"] = fakeReply{200, map[string]any{"success": true,
			"data": map[string]any{"action": "x", "item_id": item, "kind": "x"}}}
	}
	return f
}

func attendScript(t *testing.T, f *fakeAPI, script string) (out, errOut string) {
	t.Helper()
	attendIn = strings.NewReader(script)
	t.Cleanup(func() { attendIn = nil })
	out, errOut, _ = runCLI(t, f, "attend", fxGraph)
	return out, errOut
}

func TestAttendContinueTakesTheRaisedCap(t *testing.T) {
	f := routeFake(t)
	out, errOut := attendScript(t, f, "2 continue 8 $2.5 only for this step\nquit\n")
	// The item is listed with the cap it went over, before it is answered.
	if !strings.Contains(out, "cap max_turns 1; used 2 turns") || !strings.Contains(out, "[continue|split]") {
		t.Errorf("listing:\n%s", out)
	}
	if len(f.bodies) != 1 {
		t.Fatalf("bodies %v (%s)", f.bodies, errOut)
	}
	got := resolveBody(t, f)
	if got["action"] != "continue" || got["max_turns"] != 8.0 || got["max_usd"] != 2.5 || got["note"] != "only for this step" {
		t.Errorf("body %v", got)
	}
	if !strings.Contains(out, "raised: max_turns 8, max_usd 2.5 (it was: cap max_turns 1; used 2 turns)") {
		t.Errorf("no raise line:\n%s", out)
	}
}

func TestAttendContinueWithoutACapSendsNothing(t *testing.T) {
	f := routeFake(t)
	_, errOut := attendScript(t, f, "2 continue\n2 continue because it is slow\n2 continue 0\n2 continue 1.5\nquit\n")
	if len(f.bodies) != 0 {
		t.Fatalf("sent %v", f.bodies)
	}
	for _, want := range []string{"2 continue needs a limit: raised cap, e.g. 120 turns or $10", needCapSentence, "wants a whole number of turns"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("missing %q:\n%s", want, errOut)
		}
	}
	// split goes as it did: it needs no cap.
	f = routeFake(t)
	attendScript(t, f, "2 split too big\nquit\n")
	if got := resolveBody(t, f); got["action"] != "split" || got["note"] != "too big" || got["max_turns"] != nil {
		t.Errorf("split body %v", got)
	}
}

func TestAttendApproveRouteUndecidedAsksForTheProfile(t *testing.T) {
	f := routeFake(t)
	_, errOut := attendScript(t, f, "3 approve\n3 approve it looks right\nquit\n")
	if len(f.bodies) != 0 || strings.Count(errOut, "needs the profile: 3 approve profile=<id> [note...]") != 2 {
		t.Fatalf("sent %v, errors:\n%s", f.bodies, errOut)
	}
	f = routeFake(t)
	attendScript(t, f, "3 approve profile=0b1c routed by hand\nquit\n")
	if got := resolveBody(t, f); got["action"] != "approve" || got["profile_id"] != "0b1c" || got["note"] != "routed by hand" {
		t.Errorf("body %v", got)
	}
	// reject needs no profile.
	f = routeFake(t)
	attendScript(t, f, "3 reject\nquit\n")
	if got := resolveBody(t, f); got["action"] != "reject" || got["profile_id"] != nil {
		t.Errorf("reject body %v", got)
	}
}

func readEntries(t *testing.T, f *fakeAPI) []inboxEntry {
	t.Helper()
	read, err := collectInbox(context.Background(), newClient(f.URL, apiKey("test-key")), fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	return read.Entries
}

// The watch view asks for the cap after showing the current one, refuses a
// missing or unusable one before the confirm step, and shows what it will send.
func TestAskContinueAsksForTheRaisedCap(t *testing.T) {
	entries := readEntries(t, newFakeAPI(t, appendixB("lite")))
	s, effs := feed(askState{graph: fxGraph}, entries, "capped", "a")
	if s.mode != askPick || s.item.Item != kindOverCap {
		t.Fatalf("%+v %+v", s, effs)
	}
	if lines := strings.Join(askLines(s, entries, 200), "\n"); !strings.Contains(lines, "now  cap max_turns 1; used 2 turns") || !strings.Contains(lines, "1 continue") {
		t.Errorf("pick step:\n%s", lines)
	}

	s, effs = feed(s, entries, "capped", "enter")
	text := strings.Join(askLines(s, entries, 200), "\n")
	if s.mode != askText || !strings.Contains(text, "now  cap max_turns 1; used 2 turns") || !strings.Contains(text, "raised cap, e.g. 120 turns or $10") ||
		!strings.Contains(text, "raised cap (required): ") {
		t.Fatalf("text step %v:\n%s", s.mode, text)
	}

	// Nothing, words that are not a cap, and a cap that cannot be used do not go on.
	for _, tc := range []struct{ typed, say string }{
		{"", "raised cap (required) is needed"},
		{"soon", "raised cap, e.g."},
		{"0", needCapSentence},
		{"2.5", "wants a whole number of turns"},
	} {
		keys := append(strings.Split(tc.typed, ""), "enter")
		after, effs := feed(s, entries, "capped", keys...)
		last := effs[len(effs)-1]
		if after.mode != askText || !strings.Contains(last.say, tc.say) {
			t.Errorf("%q: mode %v, said %q, want %q", tc.typed, after.mode, last.say, tc.say)
		}
	}

	s, effs = feed(s, entries, "capped", "5", " ", "o", "k", "enter")
	if s.mode != askConfirm {
		t.Fatalf("mode %v: %+v", s.mode, effs[len(effs)-1])
	}
	confirm := strings.Join(askLines(s, entries, 200), "\n")
	for _, want := range []string{"action    continue", "now       cap max_turns 1; used 2 turns", "raise to  max_turns 5", "note      ok"} {
		if !strings.Contains(confirm, want) {
			t.Errorf("confirm missing %q:\n%s", want, confirm)
		}
	}
	_, effs = feed(s, entries, "capped", "y")
	w := writes(effs)
	if len(w) != 1 || w[0].Action != "continue" || w[0].Raise.MaxTurns == nil || *w[0].Raise.MaxTurns != 5 || w[0].Note != "ok" {
		t.Fatalf("wrote %+v", w)
	}
}

// y sends what the confirm step showed, through resolve, for both new asks.
func TestWatchConfirmSendsTheRaisedCapAndTheProfile(t *testing.T) {
	f := routeFake(t)
	c := newClient(f.URL, apiKey("test-key"))
	ctx := context.Background()
	needs := &needsYou{}
	read, err := collectInbox(ctx, c, fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	needs.update(read)
	var said []string
	a := &asker{st: askState{graph: fxGraph}, needs: needs, submit: answerSubmitter(ctx, c),
		say: func(s string) { said = append(said, s) }, run: func(f func()) { f() }}
	press := func(sel string, keys ...string) {
		for _, k := range keys {
			a.key(k, sel)
		}
	}

	// The row is over on turns, so the raise carries turns; the dollars go
	// with them.
	press("capped", "a", "enter", "5", " ", "$", "3", "enter", "y")
	got := resolveBody(t, f)
	if got["action"] != "continue" || got["max_usd"] != 3.0 || got["max_turns"] != 5.0 {
		t.Errorf("continue body %v", got)
	}
	if !strings.Contains(strings.Join(said, "\n"), "raised: max_turns 5, max_usd 3") {
		t.Errorf("status %q", said)
	}

	f.bodies = nil
	press("work", "a", "enter", "p", "9", " ", "g", "o", "enter")
	if confirm := strings.Join(a.lines(200), "\n"); !strings.Contains(confirm, "profile   p9") || !strings.Contains(confirm, "note      go") {
		t.Errorf("confirm:\n%s", confirm)
	}
	press("work", "y")
	if got := resolveBody(t, f); got["action"] != "approve" || got["profile_id"] != "p9" || got["note"] != "go" {
		t.Errorf("route body %v", got)
	}
}

// An approve of an undecided route cannot go on without the profile.
func TestAskApproveRouteUndecidedNeedsTheProfile(t *testing.T) {
	items := []inboxEntry{{Type: "review", ID: "route:r1", Item: kindRouteUndecided, Node: "work", Actions: actionsForKind(kindRouteUndecided)}}
	s, _ := feed(askState{graph: "g1"}, items, "work", "a", "enter") // approve is the first action
	if s.mode != askText {
		t.Fatalf("%+v", s)
	}
	text := strings.Join(askLines(s, items, 200), "\n")
	if !strings.Contains(text, "profile id (required): ") {
		t.Errorf("prompt:\n%s", text)
	}
	s, effs := feed(s, items, "work", "enter")
	if s.mode != askText || !strings.Contains(effs[0].say, "profile id (required) is needed") {
		t.Errorf("went on without a profile: %+v %+v", s, effs[0])
	}
	// reject (the second action) takes an optional note only.
	s, _ = feed(askState{graph: "g1"}, items, "work", "a", "2", "enter")
	if s.mode != askConfirm {
		t.Errorf("reject should not ask for a profile: %v", s.mode)
	}
}

// graph_over_budget (Graph Watch Lite): the new budget is the raise.
func TestAskContinueOnAnOverBudgetItemAsksForTokens(t *testing.T) {
	items := []inboxEntry{{Type: "review", ID: "graph_over_budget:g:1", Item: kindOverBudget, Node: "", Actions: []string{"continue", "dismiss"},
		Cap: "budget 10 tokens; used 60 tokens"}}
	s, _ := feed(askState{graph: "g"}, items, "", "n", "a", "enter") // from the panel
	text := strings.Join(askLines(s, items, 200), "\n")
	if s.mode != askText || !strings.Contains(text, "now  budget 10 tokens; used 60 tokens") || !strings.Contains(text, "new token budget (required): ") {
		t.Fatalf("text step:\n%s", text)
	}
	s, effs := feed(s, items, "", "5", "0", "0", "enter", "y")
	w := writes(effs)
	if len(w) != 1 || w[0].Raise.TokenBudget == nil || *w[0].Raise.TokenBudget != 500 {
		t.Fatalf("wrote %+v", w)
	}
}
