package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The answers that carry a value beyond a note.
//
// A step over its cap (node_over_cap, both servers) or an epoch over the
// graph's token budget (graph_over_budget, Graph Watch Lite's own): continue
// on either needs a raised limit in the request. The server refuses it
// without one, so graphwatch asks for it first.
//
// An undecided route (route_undecided, the hosted service's): approve needs
// the profile the node is routed to.

const (
	kindOverCap        = "node_over_cap"
	kindOverBudget     = "graph_over_budget"
	kindRouteUndecided = "route_undecided"
)

// leadingProfile reads "profile=<id>" at the front of words, as attend takes
// it; the rest is the note. ok is false when it is not there.
func leadingProfile(words []string) (profile string, rest []string, ok bool) {
	if len(words) == 0 {
		return "", nil, false
	}
	id, found := strings.CutPrefix(words[0], "profile=")
	if !found || id == "" {
		return "", nil, false
	}
	return id, words[1:], true
}

// needCapSentence is what both servers answer to a continue on a node_over_cap
// item with no usable raised cap (Graph Watch Lite's core/internal/review/caps.go
// needCap, the hosted service's internal/review/review.go): max_turns of 1 or
// more and/or max_usd above 0. Captured from a running Lite core, not written
// here.
const needCapSentence = "continue needs a raised cap: max_turns (>= 1) and/or max_usd (> 0)"

// needBudgetSentence is Graph Watch Lite's answer to a continue on a
// graph_over_budget item with no token_budget above what the epoch has used.
func needBudgetSentence(used int64) string {
	return fmt.Sprintf("continue needs a token_budget above the %d tokens this epoch has used", used)
}

// raise is the limit a person sets when answering continue: turns and/or
// dollars on a node_over_cap item, tokens on a graph_over_budget one.
type raise struct {
	MaxTurns    *int64
	MaxUSD      *float64
	TokenBudget *int64
}

func (r raise) empty() bool { return r.MaxTurns == nil && r.MaxUSD == nil && r.TokenBudget == nil }

// String names the raise in the words of the request.
func (r raise) String() string {
	var parts []string
	if r.MaxTurns != nil {
		parts = append(parts, fmt.Sprintf("max_turns %d", *r.MaxTurns))
	}
	if r.MaxUSD != nil {
		parts = append(parts, "max_usd "+formatFloat(*r.MaxUSD))
	}
	if r.TokenBudget != nil {
		parts = append(parts, fmt.Sprintf("token_budget %d", *r.TokenBudget))
	}
	return strings.Join(parts, ", ")
}

func formatFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// raiseFlags are --max-turns, --max-usd and --token-budget as typed.
type raiseFlags struct{ turns, usd, tokens string }

// parse reads the flags. A value that is not a number is a usage error in
// graphwatch's words; one that is a number the server would refuse (turns
// under 1, dollars or tokens not above 0) is the server's own sentence, since
// it is what the server would say.
func (f raiseFlags) parse() (raise, error) {
	var r raise
	if f.turns != "" {
		n, err := strconv.ParseInt(f.turns, 10, 64)
		if err != nil {
			return r, fmt.Errorf("--max-turns wants a whole number of turns, got %q", f.turns)
		}
		if n < 1 {
			return r, fmt.Errorf("%s", needCapSentence)
		}
		r.MaxTurns = &n
	}
	if f.usd != "" {
		x, err := strconv.ParseFloat(strings.TrimPrefix(f.usd, "$"), 64)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return r, fmt.Errorf("--max-usd wants a dollar amount, got %q", f.usd)
		}
		if x <= 0 {
			return r, fmt.Errorf("%s", needCapSentence)
		}
		r.MaxUSD = &x
	}
	if f.tokens != "" {
		n, err := strconv.ParseInt(f.tokens, 10, 64)
		if err != nil {
			return r, fmt.Errorf("--token-budget wants a whole number of tokens, got %q", f.tokens)
		}
		if n < 1 {
			return r, fmt.Errorf("--token-budget must be above 0 (and above the tokens the epoch has used)")
		}
		r.TokenBudget = &n
	}
	return r, nil
}

// leadingRaise reads the limits at the front of words, the way attend and the
// watch view take them in one line, and returns the rest (the note). For a
// node_over_cap item a bare number is turns and a $-number dollars (turns=5,
// usd=2.5 also work, in either order); for a graph_over_budget item a bare
// number is the new token budget (tokens=N too). The first word that is not
// one of these starts the note. A word that is one but cannot be used is an
// error, so a typo is not sent as a note.
func leadingRaise(kind string, words []string) (r raise, rest []string, err error) {
	var f raiseFlags
	i := 0
	for ; i < len(words); i++ {
		w := words[i]
		name, val, hasVal := strings.Cut(w, "=")
		switch {
		case kind == kindOverCap && isNumber(w) && f.turns == "":
			f.turns = w
		case kind == kindOverCap && (name == "turns" || name == "max_turns") && hasVal && f.turns == "":
			f.turns = val
		case kind == kindOverCap && strings.HasPrefix(w, "$") && f.usd == "":
			f.usd = w
		case kind == kindOverCap && (name == "usd" || name == "max_usd") && hasVal && f.usd == "":
			f.usd = val
		case kind == kindOverBudget && isNumber(w) && f.tokens == "":
			f.tokens = w
		case kind == kindOverBudget && (name == "tokens" || name == "token_budget") && hasVal && f.tokens == "":
			f.tokens = val
		default:
			r, err = f.parse()
			return r, words[i:], err
		}
	}
	r, err = f.parse()
	return r, nil, err
}

// isNumber is true for a word that reads as a (possibly signed) number.
func isNumber(w string) bool {
	_, err := strconv.ParseFloat(w, 64)
	return err == nil
}

// raisePrompt says what to type to raise the limit on an item of this kind.
func raisePrompt(kind string) string {
	if kind == kindOverBudget {
		return "new token budget, e.g. 500000 (above what the epoch has used), then a note if you like"
	}
	return "raised cap, e.g. 120 turns or $10 (or both: 120 $10), then a note if you like"
}

// raiseUsage is the flags that give continue its limit, for a refusal.
func raiseUsage(kind string) string {
	if kind == kindOverBudget {
		return "pass --token-budget <n>, or dismiss to leave the budget as it is"
	}
	return "pass --max-turns <n> and/or --max-usd <usd>, or split to stop the step"
}

// continueRefusal is why continue on it cannot be sent as it stands, or ""
// when it can (or when the server is the one to say, as for a kind graphwatch
// does not know). A missing figure is the server's own sentence; a figure that
// does not raise the cap in force is ours (notRaisedSentence), because both
// servers take any positive cap and the step would go over again at its next
// heartbeat.
func continueRefusal(it apiReviewItem, r raise) string {
	switch it.Kind {
	case kindOverCap:
		if r.MaxTurns == nil && r.MaxUSD == nil {
			return needCapSentence
		}
		return notRaisedSentence(it.OverCap, r)
	case kindOverBudget:
		// Only with the figure the sentence carries: never a sentence of ours
		// in the server's place.
		if r.TokenBudget == nil && it.OverBudget != nil && it.OverBudget.TokensUsed != nil {
			return needBudgetSentence(int64(*it.OverBudget.TokensUsed))
		}
	}
	return ""
}

// notRaisedSentence is why the figures a person gave do not take a step out
// of being over its cap, or "" when they do or when the row does not say
// enough to tell (no over_cap block, a shape not understood). The server then
// answers, as it always did. Both servers take any positive cap, so without
// this a cap that does not raise the one in force is accepted, the item
// clears, and the next heartbeat marks the step over again. Three things are
// refused, each named with the figure to go above:
//
//   - a figure that is not above the cap in force for it. The row's caps are
//     the graph's node_caps, not the cap in force once a person has raised it
//     (the second time a step goes over, the raise is not in them); the cap in
//     force is the one the row's reason names ("max_turns 3 exceeded: 5
//     turns", worded from the caps in force on both servers), so the larger of
//     the two is held against;
//   - a figure below what the run used: the server marks a step over when its
//     usage is above the cap, so a cap under the usage is over at once (a cap
//     equal to the usage is not, and is let through);
//   - the figure the reason names as exceeded, left out: the raise applies
//     figure by figure and the one not given stays over its cap.
func notRaisedSentence(oc *apiOverCap, r raise) string {
	if oc == nil {
		return ""
	}
	over, overCap, isOver := reasonCap(oc.Reason)
	var clauses, floors []string
	check := func(name, usedKey string, given *float64, plain, spent func(float64) string) {
		inForce, haveCap := number(oc.Caps, name)
		if isOver && over == name && (!haveCap || overCap > inForce) {
			inForce, haveCap = overCap, true
		}
		used, haveUsed := number(oc.Usage, usedKey)
		var clause string
		switch {
		case given == nil:
			if !isOver || over != name {
				return
			}
			clause = name + " was not given, and it is the cap the step is over (" + plain(inForce)
			if haveUsed {
				clause += "; the run used " + spent(used)
			}
			clause += ")"
		case haveCap && *given <= inForce:
			clause = name + " " + plain(*given) + " is not above the cap in force (" + plain(inForce) + ")"
			if haveUsed {
				clause += "; the run used " + spent(used)
			}
		case haveUsed && *given < used:
			clause = name + " " + plain(*given) + " is below what the run used (" + spent(used) + ")"
		default:
			return
		}
		// What to go above is the larger of the cap and the run's usage: a cap
		// that only equals what was used is over again at the next turn.
		var floor float64
		if haveCap {
			floor = inForce
		}
		if haveUsed && (!haveCap || used > floor) {
			floor = used
		}
		clauses = append(clauses, clause)
		floors = append(floors, plain(floor))
	}
	var turns *float64
	if r.MaxTurns != nil {
		t := float64(*r.MaxTurns)
		turns = &t
	}
	check("max_turns", "turns", turns, formatFloat, func(v float64) string { return formatFloat(v) + " turns" })
	check("max_usd", "cost_usd", r.MaxUSD, money, money)
	switch len(clauses) {
	case 0:
		return ""
	case 1:
		return clauses[0] + ". Give a cap above " + floors[0] + ", or split to stop the step."
	}
	return strings.Join(clauses, ". ") + ". Give caps above " + strings.Join(floors, " and ") + ", or split to stop the step."
}

// reasonRe finds the cap an over-cap reason names: "max_turns 3 exceeded: 5
// turns", "max_usd 2.5 exceeded: 3 spent". Both servers word it from the caps
// in force when the step went over; it names the first figure that was over.
var reasonRe = regexp.MustCompile(`\b(max_turns|max_usd) (\S+) exceeded\b`)

// reasonCap is the figure a reason says the step is over and the cap it names
// for it, ok false when the reason says neither.
func reasonCap(reason string) (name string, limit float64, ok bool) {
	m := reasonRe.FindStringSubmatch(reason)
	if m == nil {
		return "", 0, false
	}
	v, err := strconv.ParseFloat(m[2], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return "", 0, false
	}
	return m[1], v, true
}

// money is a dollar amount as a person reads it: cents at least, and more
// places only when the figure has them (a cap to go above must not be rounded
// down below what was spent).
func money(v float64) string {
	s := formatFloat(v)
	if i := strings.IndexByte(s, '.'); i < 0 || len(s)-i-1 < 2 {
		s = fmt.Sprintf("%.2f", v)
	}
	return "$" + s
}

// apiOverCap is a node_over_cap row's over_cap block (both servers): the
// reason, the caps in force and the run's usage. Caps and Usage stay raw: they
// are shown, never needed, so a shape graphwatch has not seen must not make
// the whole review list unreadable.
type apiOverCap struct {
	Reason string          `json:"reason"`
	Caps   json.RawMessage `json:"caps"`
	Usage  json.RawMessage `json:"usage"`
}

// apiOverBudget is a graph_over_budget row's over_budget block (Lite's own).
// The figures are floats only so that a form graphwatch has not seen (1e6)
// does not make the whole review list unreadable; they are whole numbers.
type apiOverBudget struct {
	TokenBudget *float64 `json:"token_budget"`
	TokensUsed  *float64 `json:"tokens_used"`
}

// number reads one numeric field of a raw JSON object; ok is false when the
// object, the field or its type is not what is expected.
func number(raw json.RawMessage, field string) (float64, bool) {
	var m map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
		return 0, false
	}
	var f float64
	// A null is "no figure", not a figure of 0 (Unmarshal accepts it silently).
	if v, ok := m[field]; !ok || string(bytes.TrimSpace(v)) == "null" || json.Unmarshal(v, &f) != nil {
		return 0, false
	}
	return f, true
}

// capSummary is the row's current limit and what has been used against it, in
// one line, "" when the row says neither. It is what a person reads before
// choosing how far to raise it.
func capSummary(it apiReviewItem) string {
	switch {
	case it.OverCap != nil:
		var caps, used []string
		if v, ok := number(it.OverCap.Caps, "max_turns"); ok {
			caps = append(caps, "max_turns "+formatFloat(v))
		}
		if v, ok := number(it.OverCap.Caps, "max_usd"); ok {
			caps = append(caps, "max_usd "+formatFloat(v))
		}
		if v, ok := number(it.OverCap.Usage, "turns"); ok {
			used = append(used, formatFloat(v)+" turns")
		}
		if v, ok := number(it.OverCap.Usage, "cost_usd"); ok {
			used = append(used, fmt.Sprintf("$%.2f", v))
		}
		return joinCap("cap", caps, used)
	case it.OverBudget != nil:
		var caps, used []string
		if b := it.OverBudget.TokenBudget; b != nil {
			caps = append(caps, fmt.Sprintf("%d tokens", int64(*b)))
		}
		if u := it.OverBudget.TokensUsed; u != nil {
			used = append(used, fmt.Sprintf("%d tokens", int64(*u)))
		}
		return joinCap("budget", caps, used)
	}
	return ""
}

func joinCap(label string, caps, used []string) string {
	var parts []string
	if len(caps) > 0 {
		parts = append(parts, label+" "+strings.Join(caps, ", "))
	}
	if len(used) > 0 {
		parts = append(parts, "used "+strings.Join(used, ", "))
	}
	return strings.Join(parts, "; ")
}
