package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// One rule for the actions of a review row, everywhere graphwatch picks,
// prints or checks them: a row whose actions field is there lists what
// resolves it now (nothing, when the list is empty); a row with no field gets
// its kind's table. These tests run rows through the decoder, as a server's
// JSON reaches it, so a nil list and an empty one cannot be mixed up on the
// way.

// ruleRow is one row of the table: the JSON as a server sends it, and what the
// rule gives.
type ruleRow struct {
	name string
	json string
	// want is actionsFor's list; wantNil is true when it must be nil (no
	// guess) and not just empty.
	want    []string
	wantNil bool
	nothing bool   // nothingResolves: the row lists no action
	cell    string // the inbox ACTIONS cell
}

var ruleRows = []ruleRow{
	{name: "absent, known kind", json: `{"kind":"verdict_pending"}`,
		want: []string{"approve", "reject"}, cell: "approve|reject"},
	{name: "null, known kind (as if absent)", json: `{"kind":"verdict_pending","actions":null}`,
		want: []string{"approve", "reject"}, cell: "approve|reject"},
	{name: "absent, unknown kind", json: `{"kind":"brand_new_kind"}`,
		wantNil: true, cell: "in the app"},
	{name: "empty, known kind", json: `{"kind":"verdict_pending","actions":[]}`,
		want: []string{}, nothing: true, cell: "none now: in the app"},
	{name: "empty, unknown kind", json: `{"kind":"brand_new_kind","actions":[]}`,
		want: []string{}, nothing: true, cell: "none now: in the app"},
	{name: "blank strings only", json: `{"kind":"verdict_pending","actions":["","  "]}`,
		want: []string{}, nothing: true, cell: "none now: in the app"},
	{name: "one action, known kind", json: `{"kind":"verdict_pending","actions":["reject"]}`,
		want: []string{"reject"}, cell: "reject"},
	{name: "one action, unknown kind", json: `{"kind":"brand_new_kind","actions":["retry"]}`,
		want: []string{"retry"}, cell: "retry"},
	{name: "several, in the row's order", json: `{"kind":"observation_review","actions":["discard","keep"]}`,
		want: []string{"discard", "keep"}, cell: "discard|keep"},
	{name: "blank strings among words are dropped", json: `{"kind":"verdict_pending","actions":["", "approve", " "]}`,
		want: []string{"approve"}, cell: "approve"},
}

func decodeRow(t *testing.T, s string) apiReviewItem {
	t.Helper()
	var it apiReviewItem
	if err := json.Unmarshal([]byte(s), &it); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return it
}

func TestActionsRuleThroughActionsFor(t *testing.T) {
	for _, r := range ruleRows {
		t.Run(r.name, func(t *testing.T) {
			it := decodeRow(t, r.json)
			got := actionsFor(it)
			if !slices.Equal(got, r.want) {
				t.Errorf("actionsFor = %v, want %v", got, r.want)
			}
			if (got == nil) != r.wantNil {
				t.Errorf("actionsFor nil = %v, want %v (nil is a kind graphwatch does not know; empty is a row with nothing)", got == nil, r.wantNil)
			}
			if it.nothingResolves() != r.nothing {
				t.Errorf("item nothingResolves = %v, want %v", it.nothingResolves(), r.nothing)
			}
			e := reviewEntry(it, nil)
			if e.nothingResolves() != r.nothing {
				t.Errorf("entry nothingResolves = %v, want %v", e.nothingResolves(), r.nothing)
			}
			if c := entryActions(e); c != r.cell {
				t.Errorf("cell %q, want %q", c, r.cell)
			}
			if c := choicesFor(e); !slices.Equal(c, r.want) {
				t.Errorf("choices %v, want %v", c, r.want)
			}
			// Nothing offered means nothing the viewer's answer flow can open.
			s, eff := startAnswer(askState{}, e)
			if len(r.want) == 0 {
				switch {
				case s.mode != askClosed:
					t.Errorf("a row with nothing to offer opened the pick step: %+v", s)
				case r.nothing && (!strings.Contains(eff.say, nothingNote) || strings.Contains(eff.say, "update graphwatch")):
					t.Errorf("say %q", eff.say)
				case !r.nothing && !strings.Contains(eff.say, inAppNote):
					t.Errorf("say %q", eff.say)
				}
			} else if s.mode != askPick {
				t.Errorf("a row with actions did not open the pick step: %+v", s)
			}
		})
	}
}

// The decoder tells absent from empty: a nil slice and a non-nil empty one.
func TestActionsDecoderKeepsAbsentApartFromEmpty(t *testing.T) {
	for in, wantListed := range map[string]bool{
		`{}`:                  false,
		`{"actions":null}`:    false,
		`{"actions":[]}`:      true,
		`{"actions":[""]}`:    true,
		`{"actions":["a"]}`:   true,
		`{"kind":"x","a":[]}`: false,
	} {
		if got := decodeRow(t, in).listsActions(); got != wantListed {
			t.Errorf("%s: listsActions = %v, want %v", in, got, wantListed)
		}
	}
}

// An absent list still uses the table, for every kind in it, and a present
// empty one uses none of them.
func TestAbsentListStillUsesTheTableForEveryKind(t *testing.T) {
	var kinds []string
	for k := range kindActions {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	if len(kinds) < 13 {
		t.Fatalf("the kind table has %d kinds", len(kinds))
	}
	for _, k := range kinds {
		absent := actionsFor(decodeRow(t, `{"kind":"`+k+`"}`))
		if !slices.Equal(absent, kindActions[k]) || len(absent) == 0 {
			t.Errorf("%s: absent list gives %v, the table has %v", k, absent, kindActions[k])
		}
		empty := actionsFor(decodeRow(t, `{"kind":"`+k+`","actions":[]}`))
		if empty == nil || len(empty) != 0 {
			t.Errorf("%s: an empty list gives %#v, want empty and not nil", k, empty)
		}
		// The list's own words win over the table, even words the table lacks.
		own := actionsFor(decodeRow(t, `{"kind":"`+k+`","actions":["zzz"]}`))
		if !slices.Equal(own, []string{"zzz"}) {
			t.Errorf("%s: a listed word gives %v", k, own)
		}
	}
}

// The inbox as it is listed and as --json carries it, through the real
// decoder and server round trip.
func ruleRoutes(rows ...map[string]any) map[string]any {
	ts := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for i, r := range rows {
		r["created_at"] = ts
		r["state"] = "open"
		if r["node_id"] == nil {
			r["node_id"] = "n" + string(rune('1'+i))
		}
	}
	nodes := make([]map[string]any, len(rows))
	for i, r := range rows {
		nodes[i] = map[string]any{"id": r["node_id"], "key": r["node_key"], "type": "task", "status": "verifying"}
	}
	items := make([]map[string]any, len(rows))
	copy(items, rows)
	return map[string]any{"/graphs/g1/review": items, "/graphs/g1/nodes": nodes, "/graphs/g1/edges": []map[string]any{}}
}

func ruleInbox() map[string]any {
	return ruleRoutes(
		map[string]any{"id": "run:aaaaaaaa-0001", "kind": "verdict_pending", "node_key": "absent"},
		map[string]any{"id": "run:aaaaaaaa-0002", "kind": "verdict_pending", "node_key": "empty", "actions": []string{}},
		map[string]any{"id": "run:aaaaaaaa-0003", "kind": "verdict_pending", "node_key": "blank", "actions": []string{"", " "}},
		map[string]any{"id": "run:aaaaaaaa-0004", "kind": "verdict_pending", "node_key": "one", "actions": []string{"reject"}},
		map[string]any{"id": "obs:aaaaaaaa-0005", "kind": "observation_review", "node_key": "several", "actions": []string{"discard", "keep"}},
		map[string]any{"id": "x:aaaaaaaa-0006", "kind": "brand_new_kind", "node_key": "unknown"},
		map[string]any{"id": "x:aaaaaaaa-0007", "kind": "brand_new_kind", "node_key": "unknown-empty", "actions": []string{}},
		map[string]any{"id": "x:aaaaaaaa-0008", "kind": "brand_new_kind", "node_key": "unknown-listed", "actions": []string{"retry"}},
	)
}

func TestInboxOutputFollowsTheActionsRule(t *testing.T) {
	f := newFakeAPI(t, ruleInbox())
	out, _, code := runCLI(t, f, "inbox", "g1")
	if code != 0 {
		t.Fatalf("code %d:\n%s", code, out)
	}
	cells := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		fs := strings.Fields(line)
		for _, key := range []string{"absent", "empty", "blank", "one", "several", "unknown", "unknown-empty", "unknown-listed"} {
			// The row is: # KIND ID NODE AGE DETAIL... ACTIONS; the node is the fourth field.
			if len(fs) > 4 && fs[3] == key {
				cells[key] = line
			}
		}
	}
	for key, want := range map[string]string{
		"absent":         "approve|reject",
		"empty":          "none now: in the app",
		"blank":          "none now: in the app",
		"one":            "reject",
		"several":        "discard|keep",
		"unknown":        "in the app",
		"unknown-empty":  "none now: in the app",
		"unknown-listed": "retry",
	} {
		line, ok := cells[key]
		if !ok {
			t.Errorf("no row for %q:\n%s", key, out)
			continue
		}
		if !strings.HasSuffix(strings.TrimSpace(line), want) {
			t.Errorf("%s: row %q does not end with %q", key, line, want)
		}
		if key != "absent" && key != "unknown" && strings.Contains(line, "approve") {
			t.Errorf("%s: offers approve: %q", key, line)
		}
	}
	f.onlyReads(t)

	// Every row is still counted: nothing resolving it does not mean nobody
	// needs to look.
	jout, _, code := runCLI(t, f, "inbox", "g1", "--json")
	if code != 0 {
		t.Fatalf("json code %d:\n%s", code, jout)
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jout), &rows); err != nil || len(rows) != 8 {
		t.Fatalf("json %v, %d rows:\n%s", err, len(rows), jout)
	}
	want := map[string]string{ // node -> the JSON of its "actions", or "" when it has none
		"absent":         `["approve","reject"]`,
		"empty":          `[]`,
		"blank":          `[]`,
		"one":            `["reject"]`,
		"several":        `["discard","keep"]`,
		"unknown":        "",
		"unknown-empty":  `[]`,
		"unknown-listed": `["retry"]`,
	}
	for _, r := range rows {
		var node string
		json.Unmarshal(r["node"], &node)
		got, has := r["actions"]
		var compact bytes.Buffer
		if has && json.Compact(&compact, got) == nil {
			got = compact.Bytes()
		}
		if w := want[node]; (w != "") != has || (has && string(got) != w) {
			t.Errorf("%s: json actions %q (present %v), want %q", node, got, has, w)
		}
	}
	// The JSON a person pipes on reads back as the same distinction.
	var back []inboxEntry
	if err := json.Unmarshal([]byte(jout), &back); err != nil {
		t.Fatal(err)
	}
	for _, e := range back {
		if e.nothingResolves() != (e.Node == "empty" || e.Node == "blank" || e.Node == "unknown-empty") {
			t.Errorf("%s read back: nothingResolves = %v (%#v)", e.Node, e.nothingResolves(), e.Actions)
		}
	}
}

// resolve: a row's own list is the service's answer to what resolves it now,
// so a word it does not list, or any word on an empty row, is refused before a
// request is sent; a row with no list is left to the service as ever.
func TestResolveFollowsTheActionsRule(t *testing.T) {
	ok := fakeReply{200, map[string]any{"success": true,
		"data": map[string]any{"action": "x", "item_id": "i", "kind": "k"}}}
	post := func(id string) map[string]fakeReply {
		return map[string]fakeReply{"/graphs/g1/review/" + id + "/resolve": ok}
	}
	type tc struct {
		name    string
		item    string // id prefix typed
		id      string // full id
		args    []string
		refused bool   // exit 2 with no request
		say     string // required in the refusal
	}
	for _, c := range []tc{
		{name: "empty row, any word", item: "run:aaaaaaaa-0002", id: "run:aaaaaaaa-0002", args: []string{"approve"}, refused: true,
			say: "nothing resolves run:aaaaaaaa-0002 (verdict_pending) as it stands now"},
		{name: "empty row, a word nothing lists", item: "run:aaaaaaaa-0002", id: "run:aaaaaaaa-0002", args: []string{"whatever"}, refused: true,
			say: "nothing resolves"},
		{name: "blank strings only", item: "run:aaaaaaaa-0003", id: "run:aaaaaaaa-0003", args: []string{"reject"}, refused: true,
			say: "nothing resolves"},
		{name: "empty row, unknown kind", item: "x:aaaaaaaa-0007", id: "x:aaaaaaaa-0007", args: []string{"retry"}, refused: true,
			say: "nothing resolves"},
		{name: "a word the row does not list", item: "run:aaaaaaaa-0004", id: "run:aaaaaaaa-0004", args: []string{"approve"}, refused: true,
			say: "approve does not resolve run:aaaaaaaa-0004 (verdict_pending) as it stands now: its row lists reject"},
		{name: "a word the row lists", item: "run:aaaaaaaa-0004", id: "run:aaaaaaaa-0004", args: []string{"reject", "--note", "no"}},
		{name: "one of several listed", item: "obs:aaaaaaaa-0005", id: "obs:aaaaaaaa-0005", args: []string{"keep"}},
		{name: "unknown kind, listed word", item: "x:aaaaaaaa-0008", id: "x:aaaaaaaa-0008", args: []string{"retry"}},
		// A row with no list is the old behaviour: the service decides.
		{name: "absent list, a table word", item: "run:aaaaaaaa-0001", id: "run:aaaaaaaa-0001", args: []string{"approve"}},
		{name: "absent list, a word the table lacks", item: "run:aaaaaaaa-0001", id: "run:aaaaaaaa-0001", args: []string{"rejudge"}},
		{name: "absent list, unknown kind", item: "x:aaaaaaaa-0006", id: "x:aaaaaaaa-0006", args: []string{"anything"}},
		// merge with a target is the service's to judge: a list leaves merge out
		// until the suspected original is live, and an explicit one needs none.
		{name: "merge --into on a row that leaves merge out", item: "obs:aaaaaaaa-0005", id: "obs:aaaaaaaa-0005", args: []string{"merge", "--into", "obs:7"}},
		{name: "merge without a target on that row", item: "obs:aaaaaaaa-0005", id: "obs:aaaaaaaa-0005", args: []string{"merge"}, refused: true,
			say: "merge does not resolve obs:aaaaaaaa-0005 (observation_review) as it stands now: its row lists discard|keep"},
		{name: "merge --into on an empty row", item: "run:aaaaaaaa-0002", id: "run:aaaaaaaa-0002", args: []string{"merge", "--into", "obs:7"}, refused: true,
			say: "nothing resolves"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeAPI(t, ruleInbox())
			f.posts = post(c.id)
			args := append([]string{"resolve", "g1", c.item}, c.args...)
			out, errOut, code := runCLI(t, f, args...)
			if c.refused {
				if code != exitUsage {
					t.Errorf("code %d, want %d (a usage error): %q", code, exitUsage, errOut)
				}
				if len(f.bodies) != 0 {
					t.Errorf("a refused word reached the server: %v", f.bodies)
				}
				if !strings.Contains(errOut, c.say) {
					t.Errorf("stderr %q does not contain %q", errOut, c.say)
				}
				if strings.Contains(c.say, "nothing resolves") && !strings.Contains(errOut, "in the app") {
					t.Errorf("the sentence does not say where to answer it: %q", errOut)
				}
				return
			}
			if code != 0 || len(f.bodies) != 1 {
				t.Fatalf("code %d, bodies %v, stderr %q, stdout %q", code, f.bodies, errOut, out)
			}
			var got resolveRequest
			if err := json.Unmarshal([]byte(f.bodies[0]), &got); err != nil || got.Action != c.args[0] {
				t.Errorf("body %s (%v)", f.bodies[0], err)
			}
		})
	}
}

// A usage mistake is still reported as one before the row is read, and the
// refusal comes before the over-cap checks, which would otherwise ask for a
// raised limit on a row nothing resolves.
func TestResolveRefusesAnEmptyOverCapRowBeforeAskingForALimit(t *testing.T) {
	f := newFakeAPI(t, ruleRoutes(map[string]any{"id": "node_over_cap:aaaaaaaa-0001", "kind": "node_over_cap", "node_key": "work", "actions": []string{}}))
	_, errOut, code := runCLI(t, f, "resolve", "g1", "node_over_cap:aaaaaaaa-0001", "continue")
	if code != exitUsage || !strings.Contains(errOut, "nothing resolves") || strings.Contains(errOut, "--max-turns") {
		t.Errorf("code %d: %q", code, errOut)
	}
	if len(f.bodies) != 0 {
		t.Errorf("bodies %v", f.bodies)
	}
}

// attend: a word typed against a row that lists nothing is refused on screen,
// and the line for it says so; a row with a list still sends its words.
func TestAttendFollowsTheActionsRule(t *testing.T) {
	f := newFakeAPI(t, ruleRoutes(
		map[string]any{"id": "run:aaaaaaaa-0002", "kind": "verdict_pending", "node_key": "empty", "actions": []string{}},
		map[string]any{"id": "run:aaaaaaaa-0004", "kind": "verdict_pending", "node_key": "one", "actions": []string{"reject"}},
	))
	f.posts = map[string]fakeReply{"/graphs/g1/review/run:aaaaaaaa-0004/resolve": {200, map[string]any{"success": true,
		"data": map[string]any{"action": "reject", "item_id": "run:aaaaaaaa-0004", "kind": "verdict_pending"}}}}
	out, errOut, code := runAttendScript(t, f, "list\n1 approve fine\n1 decide x\n2 approve\n2 reject because\nquit\n")
	if code != 0 {
		t.Fatalf("code %d:\n%s\n%s", code, out, errOut)
	}
	if !strings.Contains(out, "["+nothingNote+"]") || !strings.Contains(out, "[reject]") {
		t.Errorf("the list:\n%s", out)
	}
	if n := strings.Count(errOut, "item 1: "+nothingNote); n != 2 {
		t.Errorf("a word on the empty row was refused %d times (want 2: approve and decide):\n%s", n, errOut)
	}
	if !strings.Contains(errOut, "approve does not resolve run:aaaaaaaa-0004") {
		t.Errorf("an unlisted word on a listed row:\n%s", errOut)
	}
	if len(f.bodies) != 1 || !strings.Contains(f.bodies[0], `"action":"reject"`) {
		t.Errorf("bodies %v", f.bodies)
	}
}

// A row that lists nothing is shown in the review command's own JSON as the
// server sent it (Raw is kept), so the difference is not lost there either.
func TestReviewShowKeepsTheRowsOwnActions(t *testing.T) {
	f := newFakeAPI(t, ruleInbox())
	out, _, code := runCLI(t, f, "review", "show", "g1", "run:aaaaaaaa-0002", "--json")
	if code != 0 || !strings.Contains(out, `"actions": []`) {
		t.Errorf("code %d:\n%s", code, out)
	}
	out, _, code = runCLI(t, f, "review", "show", "g1", "run:aaaaaaaa-0001", "--json")
	if code != 0 || strings.Contains(out, `"actions"`) {
		t.Errorf("code %d:\n%s", code, out)
	}
}
