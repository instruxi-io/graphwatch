package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// continue on an over-cap item must raise the cap in force. Both servers take
// any positive cap, so a figure that is not above the cap is accepted, the
// item clears, and the next heartbeat marks the step over its cap again: the
// viewer refuses it first, with what the cap is and what the run used.
//
// Every case runs through continueRefusal, through `resolve` against both
// servers' shapes of the Appendix B plan, and (the ones that matter) through
// the needs-you popup and attend, which share resolve's code.

// raiseCase is one answer to an over-cap row whose over_cap block carries
// these caps and usage, as raw JSON ("" leaves the key out, as an older
// server does).
type raiseCase struct {
	name         string
	caps, usage  string
	reason       string   // the block's reason; "" is the one the servers would word from caps and usage, noReason leaves it out
	args         []string // the --max-turns / --max-usd flags
	refusal      string   // the sentence it is refused with, or "" when it is sent
	sentTurns    float64  // what the body must carry when sent (0: not sent as such)
	sentUSD      float64
	overCapBlock *string // "none": no over_cap block on the row at all
}

const (
	noOverCap = "none"
	noReason  = "none"
)

var raiseCases = []raiseCase{
	// One figure, turns.
	{name: "turns raised", caps: `{"max_turns":1}`, usage: `{"turns":2}`, args: []string{"--max-turns", "5"}, sentTurns: 5},
	{name: "turns raised by one over the cap only", caps: `{"max_turns":1}`, usage: `{"turns":2}`, args: []string{"--max-turns", "2"}, sentTurns: 2},
	{name: "turns equal to the cap", caps: `{"max_turns":1}`, usage: `{"turns":2}`, args: []string{"--max-turns", "1"},
		refusal: "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step."},
	{name: "turns lower than the cap", caps: `{"max_turns":5}`, usage: `{"turns":7}`, args: []string{"--max-turns", "3"},
		refusal: "max_turns 3 is not above the cap in force (5); the run used 7 turns. Give a cap above 7, or split to stop the step."},
	{name: "turns lower than the cap, run under it (over on dollars)", caps: `{"max_turns":5}`, usage: `{"turns":2}`, args: []string{"--max-turns", "4"},
		refusal: "max_turns 4 is not above the cap in force (5); the run used 2 turns. Give a cap above 5, or split to stop the step."},
	// One figure, dollars.
	{name: "usd raised", caps: `{"max_usd":2}`, usage: `{"cost_usd":2.5}`, args: []string{"--max-usd", "5"}, sentUSD: 5},
	{name: "usd equal to the cap", caps: `{"max_usd":2.5}`, usage: `{"cost_usd":2.75}`, args: []string{"--max-usd", "2.5"},
		refusal: "max_usd $2.50 is not above the cap in force ($2.50); the run used $2.75. Give a cap above $2.75, or split to stop the step."},
	{name: "usd lower than the cap", caps: `{"max_usd":10}`, usage: `{"cost_usd":10.5}`, args: []string{"--max-usd", "$3"},
		refusal: "max_usd $3.00 is not above the cap in force ($10.00); the run used $10.50. Give a cap above $10.50, or split to stop the step."},
	{name: "usd is not rounded down below what was spent", caps: `{"max_usd":1}`, usage: `{"cost_usd":1.2345}`, args: []string{"--max-usd", "1"},
		refusal: "max_usd $1.00 is not above the cap in force ($1.00); the run used $1.2345. Give a cap above $1.2345, or split to stop the step."},
	// Two figures.
	{name: "both raised", caps: `{"max_turns":1,"max_usd":2}`, usage: `{"turns":2,"cost_usd":2.5}`,
		args: []string{"--max-turns", "5", "--max-usd", "9"}, sentTurns: 5, sentUSD: 9},
	{name: "turns raised and usd not", caps: `{"max_turns":1,"max_usd":2}`, usage: `{"turns":2,"cost_usd":2.5}`,
		args:    []string{"--max-turns", "5", "--max-usd", "2"},
		refusal: "max_usd $2.00 is not above the cap in force ($2.00); the run used $2.50. Give a cap above $2.50, or split to stop the step."},
	{name: "usd raised and turns not", caps: `{"max_turns":1,"max_usd":2}`, usage: `{"turns":2,"cost_usd":2.5}`,
		args:    []string{"--max-turns", "1", "--max-usd", "9"},
		refusal: "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step."},
	{name: "neither raised", caps: `{"max_turns":1,"max_usd":2}`, usage: `{"turns":2,"cost_usd":2.5}`,
		args: []string{"--max-turns", "1", "--max-usd", "2"},
		refusal: "max_turns 1 is not above the cap in force (1); the run used 2 turns. max_usd $2.00 is not above the cap in force ($2.00); the run used $2.50. " +
			"Give caps above 2 and $2.50, or split to stop the step."},
	{name: "two figures, one cap in force: the figure without a cap is held against the usage only", caps: `{"max_turns":1}`, usage: `{"turns":2,"cost_usd":2.5}`,
		args: []string{"--max-turns", "5", "--max-usd", "3"}, sentTurns: 5, sentUSD: 3},
	{name: "two figures, one cap in force, and that one not raised", caps: `{"max_turns":1}`, usage: `{"turns":2}`,
		args:    []string{"--max-turns", "1", "--max-usd", "9"},
		refusal: "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step."},
	// What the row leaves out is the server's to judge.
	{name: "no cap in force for the figure given", caps: `{"max_usd":2}`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "empty caps", caps: `{}`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "no caps key", caps: ``, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "no over_cap block", caps: ``, usage: ``, args: []string{"--max-turns", "1"}, sentTurns: 1, overCapBlock: ptr(noOverCap)},
	{name: "no reason, no usage, no caps", caps: ``, usage: ``, reason: noReason, args: []string{"--max-turns", "1"}, sentTurns: 1},
	{name: "usage absent", caps: `{"max_turns":3}`, usage: ``, args: []string{"--max-turns", "3"},
		refusal: "max_turns 3 is not above the cap in force (3). Give a cap above 3, or split to stop the step."},
	{name: "usage empty", caps: `{"max_turns":3}`, usage: `{}`, args: []string{"--max-turns", "3"},
		refusal: "max_turns 3 is not above the cap in force (3). Give a cap above 3, or split to stop the step."},
	{name: "usage not numbers", caps: `{"max_turns":3}`, usage: `{"turns":"many"}`, args: []string{"--max-turns", "3"},
		refusal: "max_turns 3 is not above the cap in force (3). Give a cap above 3, or split to stop the step."},
	{name: "usage not an object", caps: `{"max_turns":3}`, usage: `"2 turns"`, args: []string{"--max-turns", "3"},
		refusal: "max_turns 3 is not above the cap in force (3). Give a cap above 3, or split to stop the step."},
	{name: "usage under the cap, the cap is what to go above", caps: `{"max_turns":3}`, usage: `{"turns":1}`, args: []string{"--max-turns", "2"},
		refusal: "max_turns 2 is not above the cap in force (3); the run used 1 turns. Give a cap above 3, or split to stop the step."},
	// Numbers as floats, whole or not.
	{name: "float caps, whole", caps: `{"max_turns":1.0}`, usage: `{"turns":2.0}`, args: []string{"--max-turns", "1"},
		refusal: "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step."},
	{name: "float caps, exponent", caps: `{"max_turns":1e0,"max_usd":2.5e0}`, usage: `{"turns":2e0}`, args: []string{"--max-turns", "1"},
		refusal: "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step."},
	{name: "float cap, fractional, a whole figure just under it", caps: `{"max_turns":2.5}`, usage: `{"turns":3}`, args: []string{"--max-turns", "2"},
		refusal: "max_turns 2 is not above the cap in force (2.5); the run used 3 turns. Give a cap above 3, or split to stop the step."},
	{name: "float cap, fractional, a whole figure above it", caps: `{"max_turns":2.5}`, usage: `{"turns":3}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "usd above a whole cap by a cent", caps: `{"max_usd":2}`, usage: `{"cost_usd":2.005}`, args: []string{"--max-usd", "2.01"}, sentUSD: 2.01},
	// A caps block graphwatch has not seen must neither make the item
	// unreadable nor make the refusal fire.
	{name: "caps a string", caps: `"max_turns 1"`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "caps a list", caps: `[1]`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "caps null", caps: `null`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "caps a number", caps: `1`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "cap a string", caps: `{"max_turns":"1"}`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "cap null", caps: `{"max_turns":null}`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "cap an object", caps: `{"max_turns":{"value":1}}`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "cap zero", caps: `{"max_turns":0}`, usage: `{"turns":2}`, args: []string{"--max-turns", "3"}, sentTurns: 3},
	{name: "cap negative", caps: `{"max_usd":-1}`, usage: `{"cost_usd":2}`, args: []string{"--max-usd", "3"}, sentUSD: 3},

	// A step that has already been raised once. The row's caps are the
	// graph's node_caps (cap 1 here); the cap in force is the one the reason
	// names, 3, and the step is over it again with 5 turns.
	{name: "raised before: the reason's cap is the one in force", caps: `{"max_turns":1}`, usage: `{"turns":5}`, reason: "max_turns 3 exceeded: 5 turns",
		args:    []string{"--max-turns", "3"},
		refusal: "max_turns 3 is not above the cap in force (3); the run used 5 turns. Give a cap above 5, or split to stop the step."},
	{name: "raised before, no usage on the row: the reason's cap is still the one to go above", caps: `{"max_turns":1}`, usage: ``,
		reason: "max_turns 8 exceeded: 9 turns", args: []string{"--max-turns", "5"},
		refusal: "max_turns 5 is not above the cap in force (8). Give a cap above 8, or split to stop the step."},
	{name: "raised before, the new figure is above both", caps: `{"max_turns":1}`, usage: `{"turns":5}`, reason: "max_turns 3 exceeded: 5 turns",
		args: []string{"--max-turns", "6"}, sentTurns: 6},
	{name: "raised before on dollars", caps: `{"max_usd":2}`, usage: `{"cost_usd":7.25}`, reason: "max_usd 5 exceeded: 7.25 spent",
		args:    []string{"--max-usd", "5"},
		refusal: "max_usd $5.00 is not above the cap in force ($5.00); the run used $7.25. Give a cap above $7.25, or split to stop the step."},
	{name: "a reason that is not what the servers say leaves the row's caps", caps: `{"max_turns":3}`, usage: `{"turns":5}`, reason: "over its cap",
		args:    []string{"--max-turns", "3"},
		refusal: "max_turns 3 is not above the cap in force (3); the run used 5 turns. Give a cap above 5, or split to stop the step."},
	{name: "a reason with a cap that is not a number is not used", caps: `{"max_turns":3}`, usage: `{"turns":5}`, reason: "max_turns lots exceeded: 5 turns",
		args: []string{"--max-turns", "5"}, sentTurns: 5},
	{name: "a reason's cap under the row's does not lower it", caps: `{"max_turns":4}`, usage: `{"turns":5}`, reason: "max_turns 2 exceeded: 5 turns",
		args:    []string{"--max-turns", "4"},
		refusal: "max_turns 4 is not above the cap in force (4); the run used 5 turns. Give a cap above 5, or split to stop the step."},

	// A figure above the cap but below what the run used is over again at
	// once: the cap is 1, the run used 5, and 3 is not a way out.
	{name: "above the cap, below the usage", caps: `{"max_turns":1}`, usage: `{"turns":5}`, args: []string{"--max-turns", "3"},
		refusal: "max_turns 3 is below what the run used (5 turns). Give a cap above 5, or split to stop the step."},
	{name: "equal to the usage is let through: the server marks a step over above its cap", caps: `{"max_turns":1}`, usage: `{"turns":5}`,
		args: []string{"--max-turns", "5"}, sentTurns: 5},
	{name: "dollars above the cap, below the usage", caps: `{"max_usd":2}`, usage: `{"cost_usd":2.5}`, args: []string{"--max-usd", "2.25"},
		refusal: "max_usd $2.25 is below what the run used ($2.50). Give a cap above $2.50, or split to stop the step."},
	{name: "below the usage, with no cap on the row for it", caps: `{"max_usd":2}`, usage: `{"turns":4}`, args: []string{"--max-turns", "3"},
		refusal: "max_turns 3 is below what the run used (4 turns). Give a cap above 4, or split to stop the step."},
	{name: "no cap on the row, a figure above the usage", caps: `{}`, usage: `{"cost_usd":2.5}`, args: []string{"--max-usd", "0.5"},
		refusal: "max_usd $0.50 is below what the run used ($2.50). Give a cap above $2.50, or split to stop the step."},

	// The figure the step is over, left out of the answer: the raise is
	// figure by figure, so it stays over.
	{name: "over on dollars, only turns given", caps: `{"max_turns":10,"max_usd":2}`, usage: `{"turns":3,"cost_usd":2.5}`,
		reason: "max_usd 2 exceeded: 2.5 spent", args: []string{"--max-turns", "20"},
		refusal: "max_usd was not given, and it is the cap the step is over ($2.00; the run used $2.50). Give a cap above $2.50, or split to stop the step."},
	{name: "over on dollars, dollars given too", caps: `{"max_turns":10,"max_usd":2}`, usage: `{"turns":3,"cost_usd":2.5}`,
		reason: "max_usd 2 exceeded: 2.5 spent", args: []string{"--max-turns", "20", "--max-usd", "3"}, sentTurns: 20, sentUSD: 3},
	{name: "over on turns, only dollars given", caps: `{"max_turns":1,"max_usd":2}`, usage: `{"turns":3,"cost_usd":1}`,
		reason: "max_turns 1 exceeded: 3 turns", args: []string{"--max-usd", "9"},
		refusal: "max_turns was not given, and it is the cap the step is over (1; the run used 3 turns). Give a cap above 3, or split to stop the step."},
	{name: "over on both, the reason names turns: only turns given is sent, the dollars are the server's to say", caps: `{"max_turns":1,"max_usd":2}`, usage: `{"turns":3,"cost_usd":2.5}`,
		reason: "max_turns 1 exceeded: 3 turns", args: []string{"--max-turns", "9"}, sentTurns: 9},
	{name: "over on dollars, the reason's cap is the raised one, only turns given", caps: `{"max_turns":10,"max_usd":2}`, usage: `{"turns":3,"cost_usd":7}`,
		reason: "max_usd 5 exceeded: 7 spent", args: []string{"--max-turns", "20"},
		refusal: "max_usd was not given, and it is the cap the step is over ($5.00; the run used $7.00). Give a cap above $7.00, or split to stop the step."},
	{name: "over on dollars, only turns given, and turns not raised either", caps: `{"max_turns":10,"max_usd":2}`, usage: `{"turns":3,"cost_usd":2.5}`,
		reason: "max_usd 2 exceeded: 2.5 spent", args: []string{"--max-turns", "10"},
		refusal: "max_turns 10 is not above the cap in force (10); the run used 3 turns. max_usd was not given, and it is the cap the step is over ($2.00; the run used $2.50). " +
			"Give caps above 10 and $2.50, or split to stop the step."},
}

// derivedReason is the reason a server would give for an over-cap run with
// these caps and usage: the first figure the usage is above, as both servers
// word it, or "" when it is above none.
func derivedReason(caps, usage string) string {
	c, u := json.RawMessage(caps), json.RawMessage(usage)
	if cap, ok := number(c, "max_turns"); ok {
		if used, ok := number(u, "turns"); ok && used > cap {
			return "max_turns " + formatFloat(cap) + " exceeded: " + formatFloat(used) + " turns"
		}
	}
	if cap, ok := number(c, "max_usd"); ok {
		if used, ok := number(u, "cost_usd"); ok && used > cap {
			return "max_usd " + formatFloat(cap) + " exceeded: " + formatFloat(used) + " spent"
		}
	}
	return ""
}

// overCapRow is the row's over_cap block for a case, or nil to leave the
// block off the row.
func (c raiseCase) overCapRow() map[string]any {
	if c.overCapBlock != nil && *c.overCapBlock == noOverCap {
		return nil
	}
	oc := map[string]any{}
	switch reason := c.reason; reason {
	case noReason:
	case "":
		oc["reason"] = derivedReason(c.caps, c.usage)
	default:
		oc["reason"] = reason
	}
	if c.caps != "" {
		oc["caps"] = json.RawMessage(c.caps)
	}
	if c.usage != "" {
		oc["usage"] = json.RawMessage(c.usage)
	}
	return oc
}

// capFakeWith is capFake with the case's over_cap block on the over-cap row.
func capFakeWith(t *testing.T, shape string, c raiseCase) (f *fakeAPI, item string) {
	t.Helper()
	item = "node_over_cap:" + fxCapRun
	if shape == "hosted" {
		item = "cap:" + fxCapRun
	}
	routes := appendixB(shape)
	rows := routes["/graphs/"+fxGraph+"/review"].([]map[string]any)
	for _, r := range rows {
		if r["kind"] == "node_over_cap" {
			if oc := c.overCapRow(); oc != nil {
				r["over_cap"] = oc
			} else {
				delete(r, "over_cap")
			}
		}
	}
	f = newFakeAPI(t, routes)
	f.posts = map[string]fakeReply{"/graphs/" + fxGraph + "/review/" + item + "/resolve": {200, map[string]any{
		"success": true, "data": map[string]any{"action": "continue", "item_id": item, "kind": "node_over_cap"}}}}
	return f, item
}

// The check on its own: the row as the server sent it, the raise as typed.
func TestContinueRefusalNeedsAFigureAboveTheCapInForce(t *testing.T) {
	for _, c := range raiseCases {
		t.Run(c.name, func(t *testing.T) {
			row := map[string]any{"id": "node_over_cap:r1", "kind": "node_over_cap"}
			if oc := c.overCapRow(); oc != nil {
				row["over_cap"] = oc
			}
			raw, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			var it apiReviewItem
			if err := json.Unmarshal(raw, &it); err != nil {
				t.Fatalf("the row is unreadable: %v\n%s", err, raw)
			}
			f := raiseFlags{}
			for i := 0; i+1 < len(c.args); i += 2 {
				if c.args[i] == "--max-turns" {
					f.turns = c.args[i+1]
				} else {
					f.usd = c.args[i+1]
				}
			}
			r, err := f.parse()
			if err != nil {
				t.Fatal(err)
			}
			if got := continueRefusal(it, r); got != c.refusal {
				t.Errorf("refusal\n got  %q\n want %q", got, c.refusal)
			}
		})
	}
	// Without any figure it is the server's sentence, as before.
	it := apiReviewItem{Kind: kindOverCap}
	if got := continueRefusal(it, raise{}); got != needCapSentence {
		t.Errorf("no figure: %q", got)
	}
}

// resolve: a refused answer exits 2 with the sentence and sends nothing; the
// rest are sent with exactly the figures given.
func TestResolveContinueMustRaiseTheCapInForce(t *testing.T) {
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			for _, c := range raiseCases {
				t.Run(c.name, func(t *testing.T) {
					f, item := capFakeWith(t, shape, c)
					out, errOut, code := runCLI(t, f, append([]string{"resolve", fxGraph, item, "continue"}, c.args...)...)
					if c.refusal != "" {
						if code != exitUsage || !strings.Contains(errOut, "graphwatch: "+c.refusal) {
							t.Errorf("code %d, stderr %q, want exit 2 with %q", code, errOut, c.refusal)
						}
						if len(f.bodies) != 0 {
							t.Errorf("a refused continue was sent: %v", f.bodies)
						}
						if strings.Contains(errOut, "pass --max-turns") {
							t.Errorf("the refusal is the whole sentence; the usage hint repeats it: %q", errOut)
						}
						return
					}
					if code != 0 {
						t.Fatalf("code %d: %q\n%s", code, errOut, out)
					}
					got := resolveBody(t, f)
					if got["max_turns"] != nilIfZero(c.sentTurns) || got["max_usd"] != nilIfZero(c.sentUSD) {
						t.Errorf("body %v, want turns %v usd %v", got, c.sentTurns, c.sentUSD)
					}
				})
			}
		})
	}
}

func nilIfZero(x float64) any {
	if x == 0 {
		return nil
	}
	return x
}

// The refusal is for a figure that does not raise the cap, and only that: a
// continue with no figure keeps the server's sentence and the usage line.
func TestResolveContinueWithoutAFigureKeepsTheUsageLine(t *testing.T) {
	f, item := capFake(t, "lite")
	_, errOut, code := runCLI(t, f, "resolve", fxGraph, item, "continue")
	if code != exitUsage || !strings.Contains(errOut, "graphwatch: "+needCapSentence+"\n  pass --max-turns <n> and/or --max-usd <usd>, or split to stop the step") {
		t.Errorf("code %d: %q", code, errOut)
	}
	if len(f.bodies) != 0 {
		t.Errorf("sent %v", f.bodies)
	}
}

// split needs no cap and is never held against one.
func TestResolveSplitIgnoresTheCap(t *testing.T) {
	f, item := capFake(t, "lite")
	_, errOut, code := runCLI(t, f, "resolve", fxGraph, item, "split", "--note", "too big")
	if code != 0 {
		t.Fatalf("code %d: %q", code, errOut)
	}
	if got := resolveBody(t, f); got["action"] != "split" {
		t.Errorf("body %v", got)
	}
}

// attend: `2 continue 1` on the Appendix B row (cap 1, used 2, over on turns)
// sends nothing, and neither does dollars alone, which leaves the turns over;
// a raised cap does, with or without dollars beside it.
func TestAttendContinueWithACapNotRaisedSendsNothing(t *testing.T) {
	sentence := "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step."
	notGiven := "max_turns was not given, and it is the cap the step is over (1; the run used 2 turns). Give a cap above 2, or split to stop the step."
	for _, shape := range []string{"lite", "hosted"} {
		t.Run(shape, func(t *testing.T) {
			f, _ := capFake(t, shape)
			_, errOut := attendScript(t, f, "2 continue 1\n2 continue 1 try once more\nquit\n")
			if len(f.bodies) != 0 {
				t.Errorf("sent %v", f.bodies)
			}
			if strings.Count(errOut, sentence) != 2 {
				t.Errorf("stderr:\n%s", errOut)
			}

			f, _ = capFake(t, shape)
			_, errOut = attendScript(t, f, "2 continue $0.5\nquit\n")
			if len(f.bodies) != 0 || strings.Count(errOut, notGiven) != 1 {
				t.Errorf("dollars alone: sent %v, stderr:\n%s", f.bodies, errOut)
			}

			f, _ = capFake(t, shape)
			attendScript(t, f, "2 continue 5 $0.5\nquit\n")
			if got := resolveBody(t, f); got["max_usd"] != 0.5 || got["max_turns"] != 5.0 {
				t.Errorf("turns and dollar body %v", got)
			}

			f, _ = capFake(t, shape)
			attendScript(t, f, "2 continue 2\nquit\n")
			if got := resolveBody(t, f); got["max_turns"] != 2.0 {
				t.Errorf("raised body %v", got)
			}
		})
	}
}

// The needs-you popup: the typed cap is held against the row when it is typed
// (the step stays at the text), and again when y sends it, from a fresh read,
// since the row on screen may be old.
func TestAskContinueRefusesACapNotRaisedAtTheText(t *testing.T) {
	entries := readEntries(t, newFakeAPI(t, appendixB("lite")))
	s, _ := feed(askState{graph: fxGraph}, entries, "capped", "a", "enter")
	if s.mode != askText {
		t.Fatalf("mode %v", s.mode)
	}
	sentence := "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step."
	for _, tc := range []struct {
		typed, say string // say "" is a step on to the confirm
	}{
		{"1", sentence},
		{"1 try again", sentence},
		{"turns=1", sentence},
		{"1 $5", sentence}, // a figure not raised is not dropped because the other is
		{"$1", "max_turns was not given, and it is the cap the step is over (1; the run used 2 turns). Give a cap above 2, or split to stop the step."},
		{"2", ""},
		{"5 $5", ""},
		{"3 $1", ""}, // no dollar cap or usage on this row to hold it against
	} {
		keys := append(strings.Split(tc.typed, ""), "enter")
		after, effs := feed(s, entries, "capped", keys...)
		last := effs[len(effs)-1]
		switch {
		case tc.say != "" && (after.mode != askText || last.say != tc.say):
			t.Errorf("%q: mode %v, said %q", tc.typed, after.mode, last.say)
		case tc.say == "" && after.mode != askConfirm:
			t.Errorf("%q: mode %v, said %q", tc.typed, after.mode, last.say)
		}
	}
}

// A row that was read without the cap (an older server, or one read before
// the cap was set) lets the figure through the text step; the send reads the
// row again and refuses it with nothing posted, in the popup's status line.
// The stale row here words its reason in a way graphwatch does not know and
// sends no caps or usage, so there is nothing to hold the figure against.
func TestAskContinueRefusesACapNotRaisedWhenSent(t *testing.T) {
	routes := appendixB("lite")
	review := "/graphs/" + fxGraph + "/review"
	fresh := routes[review].([]map[string]any)
	stale := make([]map[string]any, len(fresh))
	for i, r := range fresh {
		c := map[string]any{}
		for k, v := range r {
			c[k] = v
		}
		if c["kind"] == "node_over_cap" {
			c["over_cap"] = map[string]any{"reason": "over its cap"}
		}
		stale[i] = c
	}
	routes[review] = stale
	f := newFakeAPI(t, routes)
	item := "node_over_cap:" + fxCapRun
	f.posts = map[string]fakeReply{"/graphs/" + fxGraph + "/review/" + item + "/resolve": {200, map[string]any{
		"success": true, "data": map[string]any{"action": "continue", "item_id": item, "kind": "node_over_cap"}}}}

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
		say: func(s string) { said = append(said, s) }, refresh: func() {}, run: func(f func()) { f() }}
	press := func(keys ...string) {
		for _, k := range keys {
			a.key(k, "capped")
		}
	}
	press("a", "enter", "1", "enter")
	if a.st.mode != askConfirm {
		t.Fatalf("the row on screen names no cap, so the text goes on to confirm; mode %v", a.st.mode)
	}
	f.setRoute(routes, review, fresh) // the row now carries the cap in force
	press("y")
	if len(f.bodies) != 0 {
		t.Fatalf("a cap that is not raised was posted: %v", f.bodies)
	}
	got := strings.Join(said, "\n")
	if !strings.Contains(got, "max_turns 1 is not above the cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the step.") {
		t.Errorf("status %q", said)
	}
}
