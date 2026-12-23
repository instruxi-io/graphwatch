package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hostile holds what a title must not do: write the clipboard (OSC 52), open a
// CSI with the one-rune C1 form, ring, and reorder the text after it.
const hostile = "x\x1b]52;c;ZHVtbXk=\x07\u009b2J\u202ey\u2066z"

// noControls fails when s holds a control character or an override, once the
// program's own CSI sequences are taken out.
func noControls(t *testing.T, what, s string) {
	t.Helper()
	s = ansi.ReplaceAllString(s, "") // CSI only: an OSC stays
	for _, r := range s {
		if isControl(r) {
			t.Errorf("%s: %U reached the terminal: %q", what, r, s)
			return
		}
	}
}

func TestCanvasDropsControls(t *testing.T) {
	c := newCanvas(40, 3)
	c.put(0, 0, hostile+"\tq\nr", rgb{200, 200, 200}, false)
	c.putCentered(20, 1, hostile, 30, rgb{200, 200, 200}, false)
	var b strings.Builder
	c.render(&b)
	noControls(t, "canvas", b.String())
	if !strings.Contains(b.String(), "x]52;c;ZHVtbXk=2Jyz q r") {
		t.Errorf("the visible text was lost: %q", b.String())
	}
	if !strings.Contains(b.String(), "\x1b[22;38;2;") {
		t.Error("the canvas lost its own colours")
	}
}

// The header, the inspector and the picker measure text before they draw it,
// so they must measure what is drawn.
func TestDrawnTextIsPlainBeforeItIsMeasured(t *testing.T) {
	for _, p := range chromeRow(200, chromeIn{title: hostile, disp: "dispatcher: " + hostile, link: "live"}) {
		noControls(t, "header", p.text)
	}
	var st inspState
	st.Node.Key, st.Node.Title, st.Node.Status = "k", hostile, hostile
	st.RunErr, st.RouteErr = hostile, hostile
	for _, l := range inspectorLines(st, 200) {
		noControls(t, "inspector", l)
	}
	ps := pickerState{rows: []pickerRow{{ID: "g", Slug: hostile, Name: hostile, State: hostile, Nodes: 1, Counts: hostile}}, message: hostile}
	for _, l := range renderPicker(ps, 200, 10) {
		noControls(t, "picker", l)
	}
}

func TestGuardWriter(t *testing.T) {
	own := "\x1b[1mKEY\x1b[0m \x1b[22;38;2;10;20;30mrow\x1b[0m\n"
	for _, c := range []struct {
		name     string
		g        guardWriter
		in, want string
	}{
		{"own colours", guardWriter{color: true}, own, own},
		{"no colour asked for", guardWriter{}, "\x1b[1mK", `\x1b[1mK`},
		{"a style the program never writes", guardWriter{color: true}, "\x1b[8mK", `\x1b[8mK`},
		{"OSC beside a colour", guardWriter{color: true}, "\x1b[1ma\x1b]52;c;eA==\x07b\x1b[0m\n", "\x1b[1ma" + `\x1b]52;c;eA==\x07b` + "\x1b[0m\n"},
		{"the bell", guardWriter{}, "\a2 need you\n", "\a2 need you\n"},
		{"the bell alone", guardWriter{}, "\a", "\a"},
		{"override", guardWriter{}, "a\u202eb", `a\u202eb`},
		{"a raw C1 byte", guardWriter{}, "a\x9b2Jb", "a\uFFFD2Jb"},
		{"carriage return", guardWriter{}, "real\rfake", `real\x0dfake`},
	} {
		var b bytes.Buffer
		c.g.w = &b
		if n, err := c.g.Write([]byte(c.in)); n != len(c.in) || err != nil {
			t.Errorf("%s: Write = %d, %v", c.name, n, err)
		}
		if b.String() != c.want {
			t.Errorf("%s: %q, want %q", c.name, b.String(), c.want)
		}
	}
}

func TestGuardKeepsJSONTheSame(t *testing.T) {
	in := "{\"a\":\r\n \"\u009b\u202e\x7f\\u001b\"}"
	out := (&guardWriter{json: true}).guard(in)
	noControls(t, "json", strings.ReplaceAll(out, "\n", ""))
	var was, is map[string]string
	if json.Unmarshal([]byte(in), &was) != nil || json.Unmarshal([]byte(out), &is) != nil || was["a"] != is["a"] {
		t.Errorf("%q became %q", in, out)
	}
}

// Every text command over a graph whose every string is hostile.
func TestCommandsPrintNoControls(t *testing.T) {
	graph := map[string]any{"id": "g1", "slug": hostile, "name": hostile, "lifecycle": hostile, "status": hostile}
	run := map[string]any{"id": "r1", "attempt": 1, "status": hostile, "runner": hostile, "error": hostile, "report": hostile,
		"started_at": "2026-10-01T10:00:00Z", "outputs": map[string]any{hostile: hostile},
		"evidence":   []any{map[string]any{"kind": "command", "cmd": hostile, "output": hostile}},
		"validation": map[string]any{"state": hostile, "reason": hostile, "decided_by": hostile}}
	verdict := map[string]any{"id": "v1", "state": hostile, "model": hostile, "verification": map[string]any{
		"state": hostile, "policy": hostile, "reason": hostile, "decided_by": hostile, "escalated": hostile}}
	node := map[string]any{"id": "n1", "key": hostile, "type": hostile, "title": hostile, "status": hostile, "work_state": hostile, "description": hostile}
	f := newFakeAPI(t, map[string]any{
		"/graphs":                              []any{graph},
		"/graphs/g1":                           graph,
		"/graphs/g1/nodes":                     []any{node},
		"/graphs/g1/nodes/n1":                  node,
		"/graphs/g1/nodes/n1/runs":             []any{run},
		"/graphs/g1/nodes/n1/runs/r1/verdicts": []any{verdict},
		"/graphs/g1/nodes/n1/runs/r1/votes":    []any{map[string]any{"id": "o1", "voter": hostile, "vote": hostile, "note": hostile}},
		"/graphs/g1/edges":                     []any{map[string]any{"from_node_id": "n1", "to_node_id": "n1", "type": hostile}},
		"/graphs/g1/summary":                   map[string]any{"by_status": map[string]any{hostile: 1}},
		"/graphs/g1/stats":                     map[string]any{},
		"/graphs/g1/timeline":                  map[string]any{"nodes": []any{map[string]any{"node_id": "n1", "key": hostile, "title": hostile, "status": hostile}}},
		"/graphs/g1/review":                    []any{map[string]any{"id": hostile, "kind": hostile, "state": "open", "node_id": "n1", "reason": hostile, "created_at": "2026-10-01T10:00:00Z"}},
		"/graphs/g1/recall":                    []any{map[string]any{"kind": hostile, "node_key": hostile, "body": hostile}},
		"/graphs/g1/context":                   map[string]any{"content": hostile},
		"/graphs/g1/work":                      []any{node},
		"/graphs/g1/access":                    fakeRaw{http.StatusForbidden, `{"error":{"code":"\u001b]52;c;eA==\u0007","message":"\u202e\u009b2J"}}`},
		"/graphs/g1/epochs":                    fakeRaw{http.StatusInternalServerError, "\x1b]52;c;eA==\x07 not json"},
		"/graphs/g1/nodes/n1/route":            map[string]any{"tier": hostile},
	})
	refused := map[string]bool{"access": true, "epochs": true, "snapshot": true} // their error text is the test
	for _, args := range [][]string{
		{"graphs"}, {"graphs", "show", "g1"}, {"nodes", "g1"}, {"nodes", "show", "g1", "n1"}, {"edges", "g1"},
		{"tree", "g1"}, {"waterfall", "g1"}, {"runs", "g1", "n1"}, {"runs", "show", "g1", "n1", "r1"},
		{"review", "g1"}, {"inbox", "g1"}, {"recall", "g1"}, {"context", "g1"}, {"snapshot", "g1"},
		{"access", "g1"}, {"epochs", "g1"}, {"nodes", "g1", "--json"},
	} {
		out, errOut, code := runCLI(t, f, args...)
		if (code != exitOK) != refused[args[0]] || out+errOut == "" {
			t.Errorf("%q: exit %d, %q", args, code, errOut)
		}
		for _, o := range []string{out, errOut} {
			for _, r := range o {
				if isControl(r) {
					t.Errorf("%q: %U reached the terminal: %q", args, r, o)
					break
				}
			}
		}
	}
	out, _, _ := runCLI(t, f, "nodes", "g1", "--json")
	var ns []map[string]any
	if err := json.Unmarshal([]byte(out), &ns); err != nil || len(ns) != 1 || ns[0]["title"] != hostile {
		t.Errorf("--json changed the data: %v %q", err, out)
	}
}

// The tree and the waterfall are cells first: the guard would spell a control
// out after the columns were laid, so none may be in a cell.
func TestPaneCellsArePlain(t *testing.T) {
	row := make([]wfCell, 60)
	wfPut(row, 0, hostile, wfText, false)
	wfPutR(row, 60, hostile, wfText)
	for _, c := range row {
		if c.r != 0 && isControl(c.r) {
			t.Errorf("%U in a cell", c.r)
		}
	}
	if row[59].r != 'z' {
		t.Errorf("a right-aligned figure ends in %q, not at its column", row[59].r)
	}
}

func TestTailPrintsNoControls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/stream") {
			w.Write([]byte(`{"data":[]}`))
			return
		}
		b, _ := json.Marshal(map[string]any{"verb": hostile, "resource_id": hostile, "actor_account_id": hostile, "metadata": map[string]any{"from": hostile}})
		fmt.Fprintf(w, "event: activity\nid: 1\ndata: %s\n\nevent: activity\nid: 2\ndata: not json \x1b]52;c;eA==\x07 end\n\nevent: closed\ndata: {}\n\n", b)
	}))
	defer srv.Close()
	for _, args := range [][]string{{"tail", "g1"}, {"tail", "g1", "--json"}} {
		out, errOut, _ := runCLI(t, &fakeAPI{Server: srv}, args...)
		if !strings.Contains(out, "not json") {
			t.Errorf("%v did not print the events: %q %q", args, out, errOut)
		}
		for _, r := range out + errOut {
			if isControl(r) {
				t.Errorf("%v: %U reached the terminal: %q", args, r, out+errOut)
				break
			}
		}
	}
}
