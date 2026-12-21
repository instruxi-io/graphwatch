package main

import (
	"encoding/json"
	"strings"
	"time"
)

// How a step is drawn, decided in one place. The layers and mycelium views,
// the tree, the waterfall and the plain header's counts all ask stepLook, so a
// step reads the same in every layout and every count agrees with the picture.
//
// The order is the server's answers first, most specific to least:
//  1. a held entry on the frontier and its reason (a gate held by its decision,
//     a step over its cap, a step waiting on review);
//  2. the statuses that have their own look (running, failed, done, cancelled,
//     needs_review, verifying);
//  3. the server's work_state;
//  4. only when the server sent no work_state: ready or waiting worked out here
//     from the prerequisites, and the result says it was (Derived).

// stepFacts is what stepLook reads about one step.
type stepFacts struct {
	Type, Status, WorkState string
	// HeldWhy is the frontier's reason this step is held (gate_held,
	// needs_review, over_cap, or a word graphwatch has not heard of); "" when
	// it is not held or no held list was read.
	HeldWhy string
	// Ready is today's derivation (every prerequisite done or cancelled). It is
	// called only when WorkState is empty; nil counts as not ready.
	Ready func() bool
}

// stepState is how a step is drawn.
type stepState struct {
	Class   string // what the plain header counts it as (see stateLegend)
	Word    string // what the tree and the waterfall print
	Glyph   string
	Col     rgb
	Derived bool // ready or waiting was worked out here: the server sent no work_state
}

// The colours of the states that are not animated.
var (
	lookDone      = rgb{64, 196, 160}
	lookRunning   = rgb{252, 186, 30}
	lookReady     = rgb{200, 206, 222}
	lookWaiting   = rgb{92, 98, 118}
	lookFailed    = rgb{235, 64, 52}
	lookCancelled = rgb{90, 92, 104}
	lookReview    = rgb{250, 190, 60}
	lookVerifying = rgb{170, 140, 250}
	lookDecide    = rgb{250, 190, 60}
	lookHeld      = rgb{245, 130, 70}
	lookOverCap   = rgb{245, 110, 90}
)

// stateLegend is every class in the order the legends and the plain header
// name them, with its glyph and colour. always marks the ones shown at zero
// (the rest are named only when a step is in them, to keep the line short).
var stateLegend = []struct {
	Class, Glyph, Label string
	Col                 rgb
	always              bool
}{
	{"done", "●", "done", lookDone, true},
	{"running", "◐", "running", lookRunning, true},
	{"ready", "◎", "ready", lookReady, true},
	{"waiting", "○", "waiting", lookWaiting, true},
	{"failed", "◉", "failed", lookFailed, true},
	{"needs_review", "◈", "needs_review", lookReview, true},
	{"decide", "◇", "decide", lookDecide, false},
	{"held", "◫", "held", lookHeld, false},
	{"over_cap", "▲", "over cap", lookOverCap, false},
	{"verifying", "◌", "verifying", lookVerifying, false},
}

// stepLook decides how a step is drawn; see the order above.
func stepLook(f stepFacts) stepState {
	gate := f.Type == "gate"
	switch f.HeldWhy {
	case "":
	case "gate_held":
		return stepState{Class: "held", Word: "held", Glyph: "◫", Col: lookHeld}
	case "over_cap":
		return stepState{Class: "over_cap", Word: "over cap", Glyph: "▲", Col: lookOverCap}
	case "needs_review":
		return stepState{Class: "needs_review", Word: "review", Glyph: "◈", Col: lookReview}
	default: // a reason this client has not heard of: still held
		return stepState{Class: "held", Word: "held", Glyph: "◫", Col: lookHeld}
	}
	switch f.Status {
	case "running":
		return stepState{Class: "running", Word: "running", Glyph: "◐", Col: lookRunning}
	case "failed":
		return stepState{Class: "failed", Word: "failed", Glyph: "◉", Col: lookFailed}
	case "done":
		return stepState{Class: "done", Word: "done", Glyph: "●", Col: lookDone}
	case "cancelled":
		return stepState{Class: "cancelled", Word: "cancelled", Glyph: "⊘", Col: lookCancelled}
	case "needs_review":
		return stepState{Class: "needs_review", Word: "review", Glyph: "◈", Col: lookReview}
	case "verifying":
		return stepState{Class: "verifying", Word: "verifying", Glyph: "◌", Col: lookVerifying}
	}
	ready := func() stepState {
		if gate {
			return stepState{Class: "decide", Word: "decide", Glyph: "◇", Col: lookDecide}
		}
		return stepState{Class: "ready", Word: "ready", Glyph: "◎", Col: lookReady}
	}
	waiting := stepState{Class: "waiting", Word: "waiting", Glyph: "○", Col: lookWaiting}
	switch f.WorkState {
	case "looking_for_work":
		return ready()
	case "claimed":
		return stepState{Class: "running", Word: "claimed", Glyph: "◐", Col: lookRunning}
	case "looking_for_validation":
		return stepState{Class: "verifying", Word: "verifying", Glyph: "◌", Col: lookVerifying}
	case "looking_for_arbitration":
		return stepState{Class: "needs_review", Word: "review", Glyph: "◈", Col: lookReview}
	case "finished":
		return stepState{Class: "done", Word: "done", Glyph: "●", Col: lookDone}
	case "not_yet_available":
		return waiting
	case "":
		var s stepState
		if f.Ready != nil && f.Ready() {
			s = ready()
		} else {
			s = waiting
		}
		s.Derived = true
		return s
	}
	// A work state this client has not heard of: drawn as waiting, with the
	// server's own word.
	waiting.Word = strings.ReplaceAll(f.WorkState, "_", " ")
	return waiting
}

// needsWord says whether a state is one a person acts on, so the picture
// prints its word beside the step's name (decide, held, over cap).
func needsWord(s stepState) bool {
	return s.Class == "decide" || s.Class == "held" || s.Class == "over_cap"
}

// derivedNote is what a view says when it drew ready or waiting from its own
// reading of the prerequisites.
const derivedNote = "ready/waiting worked out here (no work_state sent)"

// The dispatcher's lease. The dispatcher (enforcer dispatch) keeps which
// process serves a plan on a node with this key and type, done, with
// data.dispatcher {owner, host, pid, nonce, until}. Graph Watch Lite lists it
// like a node and the hosted service keeps it as one, but it is not work: it
// is never drawn as a step, and the header says who holds it instead.
const leaseKey = "dispatcher-lease"

// leaseHolder is data.dispatcher of the lease.
type leaseHolder struct {
	Owner string `json:"owner"`
	Host  string `json:"host"`
	PID   int    `json:"pid"`
	Until string `json:"until"`
}

// nodeLeaseData is the part of a node's data that marks and fills the lease;
// the rest of data is not decoded.
type nodeLeaseData struct {
	DispatcherLease bool         `json:"dispatcher_lease"`
	Dispatcher      *leaseHolder `json:"dispatcher"`
}

// UnmarshalJSON reads the lease fields and ignores a data value of any other
// shape: a step's free-form data must never fail the whole node list.
func (d *nodeLeaseData) UnmarshalJSON(b []byte) error {
	type plain nodeLeaseData
	var p plain
	if json.Unmarshal(b, &p) == nil {
		*d = nodeLeaseData(p)
	}
	return nil
}

// leaseData reads the lease fields of a node's raw data.
func leaseData(raw json.RawMessage) nodeLeaseData {
	var d nodeLeaseData
	_ = d.UnmarshalJSON(raw)
	return d
}

// isLease says whether a node is the dispatcher's lease rather than a step:
// its key and type, or the marker the dispatcher writes into its data.
func isLease(key, typ string, d nodeLeaseData) bool {
	return key == leaseKey && (typ == "ops" || d.DispatcherLease)
}

// dispatcherText is the header's word on the lease: "dispatcher: <host>"
// while it holds, else "no dispatcher". A lease with no holder, a holder past
// its until, or an until that does not parse all mean nobody holds the plan.
func dispatcherText(h *leaseHolder, now time.Time) string {
	if h == nil || h.Host == "" {
		return "no dispatcher"
	}
	until, err := time.Parse(time.RFC3339Nano, h.Until)
	if err != nil || !until.After(now) {
		return "no dispatcher"
	}
	return "dispatcher: " + h.Host
}
