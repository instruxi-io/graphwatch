package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The over-cap answer: continue needs a raised cap, which resolve takes as
// --max-turns and --max-usd. The command the dispatcher prints for an over-cap
// step is `graphwatch resolve <graph> <item> continue --max-turns <n>` (or
// --max-usd, or split), and these run it as printed against both servers'
// shapes of the Appendix B plan.

// capFake serves the plan and answers a resolve of its over-cap item. item is
// the id the dispatcher prints for it.
func capFake(t *testing.T, shape string) (f *fakeAPI, item string) {
	t.Helper()
	item = "node_over_cap:" + fxCapRun
	if shape == "hosted" {
		item = "cap:" + fxCapRun
	}
	f = newFakeAPI(t, appendixB(shape))
	f.posts = map[string]fakeReply{"/graphs/" + fxGraph + "/review/" + item + "/resolve": {200, map[string]any{
		"success": true, "data": map[string]any{"action": "continue", "item_id": item, "kind": "node_over_cap"}}}}
	return f, item
}

func resolveBody(t *testing.T, f *fakeAPI) map[string]any {
	t.Helper()
	if len(f.bodies) != 1 {
		t.Fatalf("bodies %v", f.bodies)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(f.bodies[0]), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestResolveContinueSendsTheRaisedCap(t *testing.T) {
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				args []string
				want map[string]any
			}{
				{"turns", []string{"--max-turns", "5"}, map[string]any{"action": "continue", "max_turns": 5.0}},
				// The row is over on turns: dollars alone would leave it over.
				{"turns and dollars", []string{"--max-turns", "3", "--max-usd", "2.5"}, map[string]any{"action": "continue", "max_turns": 3.0, "max_usd": 2.5}},
				{"both and a note", []string{"--max-turns", "9", "--max-usd", "10", "--note", "worth it"},
					map[string]any{"action": "continue", "max_turns": 9.0, "max_usd": 10.0, "note": "worth it"}},
				{"=value form", []string{"--max-turns=7"}, map[string]any{"action": "continue", "max_turns": 7.0}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					f, item := capFake(t, shape)
					// Flags after the item, as the dispatcher prints them.
					out, errOut, code := runCLI(t, f, append([]string{"resolve", fxGraph, item, "continue"}, tc.args...)...)
					if code != 0 {
						t.Fatalf("code %d: %q\n%s", code, errOut, out)
					}
					got := resolveBody(t, f)
					if len(got) != len(tc.want) {
						t.Errorf("body %v, want %v", got, tc.want)
					}
					for k, v := range tc.want {
						if got[k] != v {
							t.Errorf("body %v, want %v", got, tc.want)
						}
					}
					// What the person sees: what was raised, and what it was.
					for _, want := range []string{"node_over_cap continue on capped", "raised: max_", "(it was: cap max_turns 1; used 2 turns)"} {
						if !strings.Contains(out, want) {
							t.Errorf("missing %q:\n%s", want, out)
						}
					}
				})
			}
		})
	}
}

// Flags may come before the graph, as every other command's do.
func TestResolveContinueFlagsFirstAndJSON(t *testing.T) {
	f, item := capFake(t, "lite")
	out, errOut, code := runCLI(t, f, "resolve", "--max-turns", "5", "--json", fxGraph, item, "continue")
	if code != 0 {
		t.Fatalf("code %d: %q\n%s", code, errOut, out)
	}
	if got := resolveBody(t, f); got["max_turns"] != 5.0 {
		t.Errorf("body %v", got)
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(out), &j); err != nil || j["raised"] != "max_turns 5" || j["action"] != "continue" {
		t.Errorf("json %v (%v)", j, err)
	}
}

// The server's own sentence, with nothing sent: continue on an over-cap item
// without a usable raised cap. The sentence is the one Graph Watch Lite and
// the hosted service answer (400 invalid_body), captured from a running Lite
// core.
func TestResolveContinueWithoutACapIsRefusedHere(t *testing.T) {
	const sentence = "continue needs a raised cap: max_turns (>= 1) and/or max_usd (> 0)"
	for _, shape := range []string{"lite", "hosted"} {
		for _, args := range [][]string{
			nil,
			{"--max-turns", "0"},
			{"--max-turns", "-3"},
			{"--max-usd", "0"},
			{"--max-usd", "-1"},
			{"--max-turns", "5", "--max-usd", "0"}, // the server refuses a bad half too
		} {
			f, item := capFake(t, shape)
			_, errOut, code := runCLI(t, f, append([]string{"resolve", fxGraph, item, "continue"}, args...)...)
			if code != exitUsage || !strings.Contains(errOut, "graphwatch: "+sentence) {
				t.Errorf("%s %v: code %d, %q", shape, args, code, errOut)
			}
			if len(f.bodies) != 0 {
				t.Errorf("%s %v: a refused continue was sent: %v", shape, args, f.bodies)
			}
		}
	}
	f, item := capFake(t, "lite")
	_, errOut, _ := runCLI(t, f, "resolve", fxGraph, item, "continue")
	if !strings.Contains(errOut, "--max-turns <n> and/or --max-usd <usd>, or split") {
		t.Errorf("no hint: %q", errOut)
	}
}

func TestResolveCapFlagsAreChecked(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"continue", "--max-turns", "abc"}, `--max-turns wants a whole number of turns, got "abc"`},
		{[]string{"continue", "--max-turns", "1.5"}, `--max-turns wants a whole number of turns, got "1.5"`},
		{[]string{"continue", "--max-usd", "lots"}, `--max-usd wants a dollar amount, got "lots"`},
		{[]string{"continue", "--max-usd", "NaN"}, `--max-usd wants a dollar amount, got "NaN"`},
		{[]string{"split", "--max-turns", "5"}, "raise a limit for continue, not split"},
		{[]string{"approve", "--max-usd", "5"}, "raise a limit for continue, not approve"},
		{[]string{"continue", "--max-turns", "5", "--token-budget", "900"}, "is a node_over_cap item; pass --max-turns"},
	} {
		f, item := capFake(t, "lite")
		_, errOut, code := runCLI(t, f, append([]string{"resolve", fxGraph, item}, tc.args...)...)
		if code != exitUsage || !strings.Contains(errOut, tc.want) {
			t.Errorf("%v: code %d, %q, want %q", tc.args, code, errOut, tc.want)
		}
		if len(f.bodies) != 0 {
			t.Errorf("%v reached the server: %v", tc.args, f.bodies)
		}
	}
}

func TestResolveSplitNeedsNoCap(t *testing.T) {
	f, item := capFake(t, "lite")
	f.posts["/graphs/"+fxGraph+"/review/"+item+"/resolve"] = fakeReply{200, map[string]any{"success": true,
		"data": map[string]any{"action": "split", "item_id": item, "kind": "node_over_cap"}}}
	out, errOut, code := runCLI(t, f, "resolve", fxGraph, item, "split", "--note", "too big")
	if code != 0 {
		t.Fatalf("code %d: %q\n%s", code, errOut, out)
	}
	if got := resolveBody(t, f); len(got) != 2 || got["action"] != "split" || got["note"] != "too big" {
		t.Errorf("body %v", got)
	}
	if strings.Contains(out, "raised:") {
		t.Errorf("split printed a raise:\n%s", out)
	}
}

// The id inbox shows, with the kind dropped and cut to what is unique, names
// the item: the same answer as the whole id.
func TestResolveTakesTheIDInboxShows(t *testing.T) {
	f, item := capFake(t, "lite")
	table, _, _ := runCLI(t, f, "inbox", fxGraph, "--no-color")
	var shown string
	for _, l := range strings.Split(table, "\n") {
		if strings.Contains(l, "node_over_cap") {
			shown = strings.Fields(l)[2]
		}
	}
	if shown == "" || strings.Contains(shown, "node_over_cap") || len(shown) < minIDLen || strings.HasPrefix(item, shown) {
		t.Fatalf("shown id %q in:\n%s", shown, table)
	}
	_, errOut, code := runCLI(t, f, "resolve", fxGraph, shown, "continue", "--max-turns", "5")
	if code != 0 {
		t.Fatalf("resolve %s: code %d: %q", shown, code, errOut)
	}
	// The write went to the item's whole id.
	var posted string
	for _, r := range f.requests() {
		if strings.HasPrefix(r, "POST ") {
			posted = r
		}
	}
	if !strings.HasSuffix(posted, "/review/"+item+"/resolve") {
		t.Errorf("posted %q", posted)
	}
}

// A prefix that fits several items lists them (whole, so one can be pasted)
// and sends nothing; one that fits an open item and a resolved one is the
// open one; one under four characters is not a prefix.
func TestResolveAmbiguousPrefixListsCandidates(t *testing.T) {
	f, _ := capFake(t, "lite")
	_, errOut, code := runCLI(t, f, "resolve", fxGraph, "01a298f", "retry") // both items' ids, without their kinds
	if code != exitUsage || !strings.Contains(errOut, "ambiguous") ||
		!strings.Contains(errOut, "rejections_exhausted:"+fxFlaky+":1") || !strings.Contains(errOut, "node_over_cap:"+fxCapRun) {
		t.Errorf("code %d: %q", code, errOut)
	}
	if len(f.bodies) != 0 {
		t.Errorf("sent %v", f.bodies)
	}
	_, errOut, code = runCLI(t, f, "resolve", fxGraph, "01a", "retry")
	if code != exitRuntime || !strings.Contains(errOut, `no review item "01a"`) {
		t.Errorf("short: code %d: %q", code, errOut)
	}
	// Review show lists them the same way.
	_, errOut, code = runCLI(t, f, "review", "show", fxGraph, "01a298f")
	if code != exitUsage || !strings.Contains(errOut, "node_over_cap:"+fxCapRun) {
		t.Errorf("review show: code %d: %q", code, errOut)
	}

	routes := appendixB("lite")
	rows := routes["/graphs/"+fxGraph+"/review"].([]map[string]any)
	resolved := map[string]any{"id": "node_over_cap:01a298f5-04ac-0000-0000-000000000000", "kind": "node_over_cap", "state": "resolved",
		"node_id": fxCapped, "node_key": "capped"}
	routes["/graphs/"+fxGraph+"/review"] = append(rows, resolved)
	f = newFakeAPI(t, routes)
	f.posts = map[string]fakeReply{"/graphs/" + fxGraph + "/review/node_over_cap:" + fxCapRun + "/resolve": {200, map[string]any{
		"success": true, "data": map[string]any{"action": "split", "item_id": "x", "kind": "node_over_cap"}}}}
	_, errOut, code = runCLI(t, f, "resolve", fxGraph, "01a298f5-04", "split")
	if code != 0 {
		t.Errorf("open beside resolved: code %d: %q", code, errOut)
	}
}

// Graph Watch Lite's token budget: continue needs a token_budget, and the
// sentence the server answers carries the tokens the epoch has used.
func TestResolveOverBudget(t *testing.T) {
	const g = "01a2994f-e66d-7000-9478-d4b535594374"
	item := "graph_over_budget:" + g + ":1"
	row := func(over any) map[string]any {
		r := map[string]any{"id": item, "kind": "graph_over_budget", "graph_id": g, "node_id": nil, "node_key": nil,
			"actions": []string{"continue", "dismiss"}, "reason": "over budget: token_budget 10 exceeded: 60 tokens this epoch"}
		if over != nil {
			r["over_budget"] = over
		}
		return r
	}
	fake := func(over any) *fakeAPI {
		f := newFakeAPI(t, map[string]any{
			"/graphs/" + g + "/review": []map[string]any{row(over)},
			"/graphs/" + g + "/nodes":  []any{},
			"/graphs/" + g + "/edges":  []any{},
		})
		f.posts = map[string]fakeReply{"/graphs/" + g + "/review/" + item + "/resolve": {200, map[string]any{
			"success": true, "data": map[string]any{"action": "continue", "item_id": item, "kind": "graph_over_budget"}}}}
		return f
	}
	figures := map[string]any{"token_budget": 10, "tokens_used": 60, "over": true}

	t.Run("raised", func(t *testing.T) {
		f := fake(figures)
		out, errOut, code := runCLI(t, f, "resolve", g, item, "continue", "--token-budget", "500", "--note", "more room")
		if code != 0 {
			t.Fatalf("code %d: %q\n%s", code, errOut, out)
		}
		if got := resolveBody(t, f); got["token_budget"] != 500.0 || got["note"] != "more room" || got["max_turns"] != nil {
			t.Errorf("body %v", got)
		}
		for _, want := range []string{"graph_over_budget continue on the graph", "raised: token_budget 500 (it was: budget 10 tokens; used 60 tokens)"} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q:\n%s", want, out)
			}
		}
	})
	t.Run("no budget given", func(t *testing.T) {
		f := fake(figures)
		_, errOut, code := runCLI(t, f, "resolve", g, item, "continue")
		if code != exitUsage || !strings.Contains(errOut, "graphwatch: continue needs a token_budget above the 60 tokens this epoch has used") ||
			!strings.Contains(errOut, "--token-budget <n>, or dismiss") || len(f.bodies) != 0 {
			t.Errorf("code %d: %q, sent %v", code, errOut, f.bodies)
		}
	})
	t.Run("the cap flags are for steps", func(t *testing.T) {
		f := fake(figures)
		_, errOut, code := runCLI(t, f, "resolve", g, item, "continue", "--max-turns", "5")
		if code != exitUsage || !strings.Contains(errOut, "is a graph_over_budget item; pass --token-budget") || len(f.bodies) != 0 {
			t.Errorf("code %d: %q, sent %v", code, errOut, f.bodies)
		}
	})
	t.Run("a row without the figure is the server's to refuse", func(t *testing.T) {
		// Never a sentence of ours in the server's place: it is sent, and the
		// server's own answer is what prints.
		f := fake(nil)
		f.posts["/graphs/"+g+"/review/"+item+"/resolve"] = fakeReply{400, map[string]any{"success": false,
			"error": map[string]any{"code": "invalid_body", "message": "continue needs a token_budget above the 60 tokens this epoch has used"}}}
		_, errOut, code := runCLI(t, f, "resolve", g, item, "continue")
		if code != exitRuntime || len(f.bodies) != 1 || !strings.Contains(errOut, "400 invalid_body: continue needs a token_budget above the 60 tokens") {
			t.Errorf("code %d: %q, sent %v", code, errOut, f.bodies)
		}
	})
	t.Run("dismiss needs nothing", func(t *testing.T) {
		f := fake(figures)
		f.posts["/graphs/"+g+"/review/"+item+"/resolve"] = fakeReply{200, map[string]any{"success": true,
			"data": map[string]any{"action": "dismiss", "item_id": item, "kind": "graph_over_budget"}}}
		_, errOut, code := runCLI(t, f, "resolve", g, item, "dismiss")
		if code != 0 || len(resolveBody(t, f)) != 1 {
			t.Errorf("code %d: %q, sent %v", code, errOut, f.bodies)
		}
	})
}

// A kind graphwatch does not know that takes continue is the server's to
// judge: nothing is refused here, and a raised cap is passed along.
func TestResolveContinueOnAnUnknownKindIsPassedAlong(t *testing.T) {
	routes := appendixB("lite")
	rows := routes["/graphs/"+fxGraph+"/review"].([]map[string]any)
	routes["/graphs/"+fxGraph+"/review"] = append(rows, map[string]any{"id": "brand_new:x1y2z3w4", "kind": "brand_new", "node_id": fxWork,
		"node_key": "work", "actions": []string{"continue"}})
	f := newFakeAPI(t, routes)
	f.posts = map[string]fakeReply{"/graphs/" + fxGraph + "/review/brand_new:x1y2z3w4/resolve": {200, map[string]any{"success": true,
		"data": map[string]any{"action": "continue", "item_id": "brand_new:x1y2z3w4", "kind": "brand_new"}}}}
	_, errOut, code := runCLI(t, f, "resolve", fxGraph, "x1y2z3w4", "continue", "--max-usd", "3")
	if code != 0 || resolveBody(t, f)["max_usd"] != 3.0 {
		t.Errorf("code %d: %q, sent %v", code, errOut, f.bodies)
	}
}

func TestResolveHelpListsTheCapFlags(t *testing.T) {
	out, _, code := runCLI(t, nil, "help", "resolve")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{"-max-turns", "-max-usd", "-token-budget", "continue --max-turns <n> and/or --max-usd <usd>, split", "continue --token-budget <n>, dismiss"} {
		if !strings.Contains(out, want) {
			t.Errorf("help resolve missing %q:\n%s", want, out)
		}
	}
}
