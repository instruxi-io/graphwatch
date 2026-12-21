package main

import (
	"context"
	"strings"
	"testing"
)

func TestShortestPrefixes(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		min  int
		want []string
	}{
		{"never fewer than the minimum", []string{"abcdefgh1111", "xyzxyzxy2222"}, 8, []string{"abcdefgh", "xyzxyzxy"}},
		{"grows until the neighbours differ", []string{"01a298f4-aaaa", "01a298f4-aaab", "01a298f4-b"}, 8, []string{"01a298f4-aaaa", "01a298f4-aaab", "01a298f4-b"}},
		{"only as far as needed", []string{"01a298f4-fd8b-7000", "01a298f4-fdbf-7000", "01a298f5-04ac-7000"}, 8, []string{"01a298f4-fd8", "01a298f4-fdb", "01a298f5"}},
		{"the same id twice reads the same", []string{"01a298f4-aaaa-1", "01a298f4-aaaa-1", "01a298f4-bbbb-2"}, 8, []string{"01a298f4-a", "01a298f4-a", "01a298f4-b"}},
		{"an id that is a prefix of another is shown whole", []string{"abcdefghij", "abcdefghijklm"}, 8, []string{"abcdefghij", "abcdefghijk"}},
		{"shorter than the minimum is shown whole", []string{"abc", "abd"}, 8, []string{"abc", "abd"}},
		{"nothing", nil, 8, []string{}},
		{"empty ids stay empty", []string{"", "01a298f4-1", ""}, 8, []string{"", "01a298f4", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := shortestPrefixes(tc.in, tc.min)
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Graph Watch Lite's item ids start with their kind, which the kind column
// already says; two different items never come out reading the same.
func TestTableIDsDropTheKindAndStayUnique(t *testing.T) {
	got := tableIDs([]idRow{
		{"node_over_cap:01a298f5-04ac-7000-8bb9-a6d0c7aabe0f", "node_over_cap"},
		{"rejections_exhausted:01a298f4-fe4a-7000-aa10-e770b8bce8ec:1", "rejections_exhausted"},
		{"01a298f4-fd8b-7000-87ea-e3f0811421bc", ""},                  // a gate: nothing to drop
		{"cap:01a298f5-0380-7000-af4e-9b22b444b551", "node_over_cap"}, // a hosted id does not start with its kind
	})
	want := []string{"01a298f5", "01a298f4-fe", "01a298f4-fd", "cap:01a2"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}

	// Two kinds on one id: dropped, they would read the same, so they keep
	// their kinds (cut to what tells them apart).
	rows := []idRow{
		{"node_over_cap:01a298f5-04ac-7000-8bb9-a6d0c7aabe0f", "node_over_cap"},
		{"landing_blocked:01a298f5-04ac-7000-8bb9-a6d0c7aabe0f", "landing_blocked"},
	}
	clash := tableIDs(rows)
	if clash[0] == clash[1] || !strings.HasPrefix(rows[0].id, clash[0]) || !strings.HasPrefix(rows[1].id, clash[1]) {
		t.Errorf("clash %q", clash)
	}
}

// The ids shown in inbox are what resolve and decide take: no two rows show
// the same one, each is at least 8 characters, and each names its own item.
func TestInboxIDsAreUniqueAndUsable(t *testing.T) {
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			routes := appendixB(shape)
			// A second exhausted step: two of one kind, which the first eight
			// characters (or the kind) could not tell apart.
			const fxFlaky2 = "01a298f4-fe99-7000-b1b1-0a0a0a0a0a0a"
			rows := routes["/graphs/"+fxGraph+"/review"].([]map[string]any)
			second := map[string]any{}
			for k, v := range rows[0] {
				second[k] = v
			}
			second["node_id"], second["node_key"] = fxFlaky2, "flaky2"
			if shape == "lite" {
				second["id"] = "rejections_exhausted:" + fxFlaky2 + ":1"
			} else {
				second["id"] = "held:" + fxFlaky2 + ":1"
			}
			routes["/graphs/"+fxGraph+"/review"] = append(rows, second)
			f := newFakeAPI(t, routes)
			out, _, code := runCLI(t, f, "inbox", fxGraph, "--no-color")
			if code != 0 {
				t.Fatalf("code %d:\n%s", code, out)
			}
			read, err := collectInbox(context.Background(), newClient(f.URL, apiKey("test-key")), fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			if len(read.Entries) != 5 {
				t.Fatalf("%d entries", len(read.Entries))
			}
			shown := idColumn(t, out)
			if len(shown) != 5 {
				t.Fatalf("ids %q in:\n%s", shown, out)
			}
			seen := map[string]bool{}
			items, err := newClient(f.URL, apiKey("test-key")).reviewItems(context.Background(), fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			for i, id := range shown {
				if seen[id] {
					t.Errorf("two rows show %q:\n%s", id, out)
				}
				seen[id] = true
				if len(id) < minIDLen {
					t.Errorf("%q is under %d characters", id, minIDLen)
				}
				e := read.Entries[i]
				switch e.Type {
				case "review":
					if strings.HasPrefix(id, e.Item+":") || strings.HasPrefix(e.Item, id) {
						t.Errorf("%q still starts with the kind %s, which has its own column", id, e.Item)
					}
					m := reviewMatches(items, id)
					if len(m) != 1 || m[0].ID != e.ID {
						t.Errorf("%q names %d items, want only %s", id, len(m), e.ID)
					}
				case "gate":
					nodes, err := newClient(f.URL, apiKey("test-key")).nodesFull(context.Background(), fxGraph)
					if err != nil {
						t.Fatal(err)
					}
					if m := gatesByPrefix(nodes, id); len(m) != 1 || m[0].ID != e.ID {
						t.Errorf("%q names %d gates, want only %s", id, len(m), e.ID)
					}
				}
			}
			if shape == "lite" && strings.Contains(out, "rejectio ") {
				t.Errorf("an id is still the first eight characters of its kind:\n%s", out)
			}
		})
	}
}

// idColumn is the ID column of an inbox table, one value per row.
func idColumn(t *testing.T, table string) []string {
	t.Helper()
	lines := strings.Split(table, "\n")
	head := strings.Fields(lines[0])
	col := -1
	for i, h := range head {
		if h == "ID" {
			col = i
		}
	}
	if col < 0 {
		t.Fatalf("no ID column:\n%s", table)
	}
	var out []string
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "" {
			break
		}
		// Every cell before ID is one word: "#" and "KIND".
		out = append(out, strings.Fields(l)[col])
	}
	return out
}

// review lists the same ids, one column each, and review show takes them.
func TestReviewTableIDsAreUniqueAndShowTakesThem(t *testing.T) {
	f := newFakeAPI(t, appendixB("lite"))
	out, _, code := runCLI(t, f, "review", fxGraph, "--no-color")
	if code != 0 {
		t.Fatalf("code %d:\n%s", code, out)
	}
	var items []string
	for _, l := range strings.Split(out, "\n")[1:3] {
		items = append(items, strings.Fields(l)[0])
	}
	if items[0] == items[1] || strings.Contains(out, "rejectio ") || strings.Contains(out, "node_ove ") {
		t.Fatalf("ids %q:\n%s", items, out)
	}
	for _, id := range items {
		shown, errOut, code := runCLI(t, f, "review", "show", fxGraph, id, "--no-color")
		if code != 0 || !strings.Contains(shown, "item:   ") {
			t.Errorf("review show %s: code %d %q\n%s", id, code, errOut, shown)
		}
	}
	shown, _, _ := runCLI(t, f, "review", "show", fxGraph, items[1], "--no-color")
	for _, want := range []string{"item:   node_over_cap:" + fxCapRun, "limit:  cap max_turns 1; used 2 turns"} {
		if !strings.Contains(shown, want) {
			t.Errorf("review show missing %q:\n%s", want, shown)
		}
	}
}

// decide takes the start of a gate's id (what inbox shows), and lists the
// gates when the start fits several.
func TestDecideTakesAGateIDPrefix(t *testing.T) {
	f := newFakeAPI(t, appendixB("lite"))
	f.posts = map[string]fakeReply{"/graphs/" + fxGraph + "/nodes/" + fxShip + "/decide": {200, map[string]any{
		"success": true, "data": map[string]any{"frontier": []map[string]any{}}}}}
	out, errOut, code := runCLI(t, f, "decide", fxGraph, "01a298f4-fd8", "ship")
	if code != 0 || !strings.Contains(out, `ship_gate decided "ship"`) {
		t.Fatalf("code %d: %q\n%s", code, errOut, out)
	}

	f.bodies = nil
	_, errOut, code = runCLI(t, f, "decide", fxGraph, "01a298f4-fd", "ship") // ship_gate and hold_gate
	if code != 2 || !strings.Contains(errOut, "ambiguous") || !strings.Contains(errOut, fxShip) || !strings.Contains(errOut, fxHold) || len(f.bodies) != 0 {
		t.Errorf("ambiguous: code %d, %q, bodies %v", code, errOut, f.bodies)
	}
	_, errOut, code = runCLI(t, f, "decide", fxGraph, "01a", "ship") // under 4 characters
	if code != 1 || !strings.Contains(errOut, `no node "01a"`) {
		t.Errorf("short: code %d, %q", code, errOut)
	}
}

// onlyShipNeedsYou is Appendix B after hold_gate was decided: it is no longer
// held, so ship_gate is the one gate that needs a person, while hold_gate is still a
// gate of the graph whose id starts the same way.
func onlyShipNeedsYou(shape string) map[string]any {
	routes := appendixB(shape)
	fr := routes["/graphs/"+fxGraph+"/frontier"].(fakeEnvelope)
	var held []map[string]any
	for _, h := range fr["held"].([]map[string]any) {
		if h["node_id"] != fxHold {
			held = append(held, h)
		}
	}
	fr["held"] = held
	return routes
}

// The id inbox shows for a gate is the one decide takes, even when the gates
// that do not need a decision share its start. Only the gates in the inbox
// are told apart by inbox, so decide looks at those first, as resolve looks
// at open items before resolved ones.
func TestDecideTakesTheShownIDWhenGatesThatNeedNothingShareIt(t *testing.T) {
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			f := newFakeAPI(t, onlyShipNeedsYou(shape))
			f.posts = map[string]fakeReply{"/graphs/" + fxGraph + "/nodes/" + fxShip + "/decide": {200, map[string]any{
				"success": true, "data": map[string]any{"frontier": []map[string]any{}}}}}
			out, _, code := runCLI(t, f, "inbox", fxGraph, "--no-color")
			if code != 0 {
				t.Fatalf("code %d:\n%s", code, out)
			}
			read, err := collectInbox(context.Background(), newClient(f.URL, apiKey("test-key")), fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			shown := idColumn(t, out)
			var id string
			for i, e := range read.Entries {
				if e.Type == "gate" {
					if id != "" {
						t.Fatalf("more than one gate needs you:\n%s", out)
					}
					id = shown[i]
				}
			}
			nodes, err := newClient(f.URL, apiKey("test-key")).nodesFull(context.Background(), fxGraph)
			if err != nil {
				t.Fatal(err)
			}
			if id == "" || len(gatesByPrefix(nodes, id)) < 2 {
				// The point of the test: the shown id fits ship_gate and hold_gate.
				t.Fatalf("id %q fits %d gates, want 2 or more:\n%s", id, len(gatesByPrefix(nodes, id)), out)
			}

			out, errOut, code := runCLI(t, f, "decide", fxGraph, id, "ship")
			if code != 0 || !strings.Contains(out, `ship_gate decided "ship"`) {
				t.Fatalf("decide %s: code %d: %q\n%s", id, code, errOut, out)
			}
		})
	}
}

// When no gate that the prefix fits needs a decision, or two of them do, the
// prefix is still ambiguous: every candidate is listed and nothing is sent.
func TestDecideStaysAmbiguousWhenNoSingleGateNeedsYou(t *testing.T) {
	routes := onlyShipNeedsYou("lite")
	// ship_gate no longer needs a decision either (the frontier is empty).
	routes["/graphs/"+fxGraph+"/frontier"] = fakeEnvelope{"data": []any{}, "held": []map[string]any{}}
	f := newFakeAPI(t, routes)
	_, errOut, code := runCLI(t, f, "decide", fxGraph, "01a298f4-fd", "ship")
	if code != 2 || !strings.Contains(errOut, "ambiguous") || !strings.Contains(errOut, fxShip) || !strings.Contains(errOut, fxHold) {
		t.Errorf("code %d, %q", code, errOut)
	}
	for _, r := range f.requests() {
		if strings.HasPrefix(r, "POST ") {
			t.Errorf("an ambiguous prefix sent %s", r)
		}
	}
}

// --limit cuts rows, not ids: an id read from a cut table still names one
// item, because it is unique among every item listed, not only among the rows
// left.
func TestLimitedTablesShowIDsThatAreUniqueAmongTheRowsCut(t *testing.T) {
	// Three open items whose ids share their first characters; one row is shown.
	routes := appendixB("lite")
	const fxFlaky2 = "01a298f4-fe99-7000-b1b1-0a0a0a0a0a0a"
	rows := routes["/graphs/"+fxGraph+"/review"].([]map[string]any)
	second := map[string]any{}
	for k, v := range rows[0] {
		second[k] = v
	}
	second["id"], second["node_id"], second["node_key"] = "rejections_exhausted:"+fxFlaky2+":1", fxFlaky2, "flaky2"
	routes["/graphs/"+fxGraph+"/review"] = append(rows, second)
	f := newFakeAPI(t, routes)

	out, _, code := runCLI(t, f, "review", fxGraph, "--limit", "1", "--no-color")
	if code != 0 {
		t.Fatalf("code %d:\n%s", code, out)
	}
	id := strings.Fields(strings.Split(out, "\n")[1])[0]
	items, err := newClient(f.URL, apiKey("test-key")).reviewItems(context.Background(), fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	if m := reviewMatches(items, id); len(m) != 1 {
		t.Errorf("review --limit 1 shows %q, which names %d items:\n%s", id, len(m), out)
	}
	if shown, errOut, code := runCLI(t, f, "review", "show", fxGraph, id, "--no-color"); code != 0 || !strings.Contains(shown, "item:   ") {
		t.Errorf("review show %s: code %d %q\n%s", id, code, errOut, shown)
	}

	// The same in the inbox: the first row's id names only its own item.
	out, _, code = runCLI(t, f, "inbox", fxGraph, "--limit", "1", "--no-color")
	if code != 0 {
		t.Fatalf("code %d:\n%s", code, out)
	}
	id = idColumn(t, out)[0]
	if m := reviewMatches(items, id); len(m) != 1 {
		t.Errorf("inbox --limit 1 shows %q, which names %d items:\n%s", id, len(m), out)
	}
}
