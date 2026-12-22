package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// The watch view answers what needs you: the same items `attend` lists, the
// same writes `attend` makes (sendAnswer), and never without an explicit
// keystroke followed by a y/N confirm that shows exactly what will be sent.
// --read-only removes the answer keys and the writer altogether.

// watchReadOnly is the --read-only flag; watchNoBell is --no-bell.
var (
	watchReadOnly bool
	watchNoBell   bool
)

// needsYou holds the latest inbox read for the header badge, the panel and
// the bell. seen is every item id this session has announced, so an item
// rings once when it first appears and never again on a refresh.
type needsYou struct {
	mu    sync.Mutex
	items []inboxEntry
	local bool // the last read was worked out here (no held list from the server)
	known bool
	seen  map[string]bool
}

func needsKey(e inboxEntry) string { return e.Type + ":" + e.ID }

// update stores a fresh read and returns how many of its items this session
// has not seen before. An item that leaves and comes back is not new. The
// first read is the baseline: what already waits when the view opens is on
// the screen, so it rings nothing.
func (n *needsYou) update(read inboxRead) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen == nil {
		n.seen = map[string]bool{}
	}
	fresh := 0
	for _, e := range read.Entries {
		if k := needsKey(e); !n.seen[k] {
			n.seen[k] = true
			fresh++
		}
	}
	if !n.known {
		fresh = 0
	}
	n.items, n.local, n.known = read.Entries, read.Local, true
	return fresh
}

// isLocal reports whether the last read was worked out here.
func (n *needsYou) isLocal() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.local
}

// snapshot returns the items and whether any read has succeeded yet.
func (n *needsYou) snapshot() ([]inboxEntry, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]inboxEntry(nil), n.items...), n.known
}

// needsMinGap is the least time between two needs-you reads: a burst of
// stream events is one read, not one per event. A variable for tests.
var needsMinGap = time.Second

// startNeeds re-reads the inbox through collectInbox (attend's source) on the
// shared poll and, through the returned poke, on stream events, at most once
// per needsMinGap. ring is called once per newly arrived item; nil rings
// nothing (--no-bell). onRead, when set, sees every successful read (the
// header's held and review counts come from it).
func startNeeds(ctx context.Context, c *client, graphID string, n *needsYou, tick <-chan struct{}, ring func(), onRead func(inboxRead)) (poke func()) {
	kick := make(chan struct{}, 1)
	go func() {
		var last time.Time
		for {
			if wait := needsMinGap - time.Since(last); !last.IsZero() && wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
			last = time.Now()
			if read, err := collectInbox(ctx, c, graphID); err == nil {
				for i := n.update(read); i > 0 && ring != nil; i-- {
					ring()
				}
				if onRead != nil {
					onRead(read)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-kick:
			case <-tick:
			}
		}
	}()
	return func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
}

// askMode is where the answer flow is.
type askMode int

const (
	askClosed  askMode = iota // the graph has the keys
	askPanel                  // the needs-you list is open
	askPick                   // choosing a decision or an action
	askText                   // typing a note (or a merge target / reply text)
	askConfirm                // y sends, anything else cancels
)

// askState is the answer flow's whole state. It is a value: askUpdate returns
// the next one, so every transition is testable without a terminal.
type askState struct {
	mode     askMode
	readOnly bool
	graph    string
	cursor   int // panel row
	// localNote marks a list worked out here, not read from the server.
	localNote string
	item      inboxEntry // the item being answered
	choices   []string
	choice    int
	text      string
}

// askEffect is what a key asks the loop to do beyond the state change.
type askEffect struct {
	pass  bool    // not consumed: graph navigation and quit see the key
	jump  string  // select this node key in the graph
	write *answer // a confirmed answer to send
	say   string  // a status line
}

// choicesFor is what can be picked for an item: a gate's own options, else
// approve/reject (what decide takes on a gate that lists none); a review
// item's actions as inbox and attend show them. A review item of a kind
// graphwatch does not know, a row that lists no action, and a held step with
// no review item, offer nothing: a guessed word would only be refused by the
// server.
func choicesFor(e inboxEntry) []string {
	switch e.Type {
	case "gate":
		if len(e.Options) > 0 {
			return e.Options
		}
		return []string{"approve", "reject"}
	case "review":
		return e.Actions
	}
	return nil
}

// textPrompt names what the text step asks for, and whether it may be empty.
func textPrompt(e inboxEntry, action string) (string, bool) {
	switch {
	case action == "merge":
		return "observation id to merge into", false
	case action == "reply":
		return "reply text", false
	case action == "override":
		return "note (required)", false
	case action == "continue" && e.Item == kindOverCap:
		return "raised cap (required)", false
	case action == "continue" && e.Item == kindOverBudget:
		return "new token budget (required)", false
	case action == "approve" && e.Item == kindRouteUndecided:
		return "profile id (required)", false
	}
	return "note (optional, enter to skip)", true
}

// textHint is what to type there, when it is not plain: the line under the
// prompt.
func textHint(e inboxEntry, action string) string {
	switch {
	case action == "continue" && (e.Item == kindOverCap || e.Item == kindOverBudget):
		return raisePrompt(e.Item)
	case action == "approve" && e.Item == kindRouteUndecided:
		return "the profile the node is routed to, then a note if you like"
	}
	return ""
}

// checkText says what is wrong with the text typed so far, when the action
// reads it as more than a note; "" when it can go on to the confirm step.
func (s askState) checkText() string {
	switch a := s.choices[s.choice]; {
	case a == "continue" && (s.item.Item == kindOverCap || s.item.Item == kindOverBudget):
		r, _, err := leadingRaise(s.item.Item, strings.Fields(s.text))
		switch {
		case err != nil:
			return err.Error()
		case r.empty():
			return textHint(s.item, a)
		case s.item.Item == kindOverCap:
			// The same refusal resolve gives, before the confirm step. The
			// read at y is still the one that decides: this row may be old.
			return notRaisedSentence(s.item.over, r)
		}
	}
	return ""
}

// startAnswer opens the pick step for e, or says why it cannot.
func startAnswer(s askState, e inboxEntry) (askState, askEffect) {
	choices := choicesFor(e)
	if len(choices) == 0 {
		s.mode = askClosed
		if e.nothingResolves() {
			return s, askEffect{say: itemLabel(e) + ": " + nothingNote}
		}
		return s, askEffect{say: itemLabel(e) + ": " + inAppNote}
	}
	s.mode, s.item, s.choices, s.choice, s.text = askPick, e, choices, 0, ""
	return s, askEffect{}
}

// itemsOnNode is the needs-you items held by one node key.
func itemsOnNode(items []inboxEntry, key string) []inboxEntry {
	var out []inboxEntry
	for _, e := range items {
		if key != "" && e.Node == key {
			out = append(out, e)
		}
	}
	return out
}

// askUpdate applies one key. items is the current needs-you list and selKey
// the graph's selected node key. Pure: no I/O, no clock. ctrl-c always passes
// so the loop can restore the terminal and leave.
func askUpdate(s askState, items []inboxEntry, selKey, k string) (askState, askEffect) {
	if k == "ctrl-c" {
		return s, askEffect{pass: true}
	}
	switch s.mode {
	case askClosed:
		switch k {
		case "n":
			s.mode, s.cursor = askPanel, 0
			return s, askEffect{}
		case "a":
			if s.readOnly {
				return s, askEffect{pass: true}
			}
			on := itemsOnNode(items, selKey)
			if len(on) == 0 {
				return s, askEffect{say: "nothing on the selected node needs you; n lists what does"}
			}
			return startAnswer(s, on[0])
		}
		return s, askEffect{pass: true}
	case askPanel:
		switch k {
		case "up", "k":
			if s.cursor > 0 {
				s.cursor--
			}
		case "down", "j":
			if s.cursor < len(items)-1 {
				s.cursor++
			}
		case "enter":
			if s.cursor < len(items) {
				s.mode = askClosed
				return s, askEffect{jump: items[s.cursor].Node}
			}
		case "a":
			if !s.readOnly && s.cursor < len(items) {
				return startAnswer(s, items[s.cursor])
			}
		case "n", "esc":
			s.mode = askClosed
		case "q":
			return s, askEffect{pass: true}
		}
		return s, askEffect{}
	case askPick:
		switch k {
		case "up", "k", "left", "h":
			if s.choice > 0 {
				s.choice--
			}
		case "down", "j", "right", "l":
			if s.choice < len(s.choices)-1 {
				s.choice++
			}
		case "enter":
			s.mode, s.text = askText, ""
		case "esc":
			return cancelAnswer(s)
		default:
			if len(k) == 1 && k[0] >= '1' && k[0] <= '9' && int(k[0]-'1') < len(s.choices) {
				s.choice = int(k[0] - '1')
				s.mode, s.text = askText, ""
			}
		}
		return s, askEffect{}
	case askText:
		switch k {
		case "enter":
			label, optional := textPrompt(s.item, s.choices[s.choice])
			if !optional && strings.TrimSpace(s.text) == "" {
				return s, askEffect{say: label + " is needed: " + textHint(s.item, s.choices[s.choice])}
			}
			if why := s.checkText(); why != "" {
				return s, askEffect{say: why}
			}
			s.mode = askConfirm
		case "esc":
			return cancelAnswer(s)
		case "backspace":
			if r := []rune(s.text); len(r) > 0 {
				s.text = string(r[:len(r)-1])
			}
		default:
			if len([]rune(k)) == 1 && len(s.text) < 4000 {
				s.text += k
			}
		}
		return s, askEffect{}
	case askConfirm:
		if k == "y" || k == "Y" {
			a := s.pending()
			s.mode = askClosed
			return s, askEffect{write: &a, say: "sending " + a.Action + " on " + clean(a.Item.Node) + "..."}
		}
		return cancelAnswer(s)
	}
	return s, askEffect{pass: true}
}

func cancelAnswer(s askState) (askState, askEffect) {
	s.mode, s.text = askClosed, ""
	return s, askEffect{say: "cancelled: nothing was written"}
}

// pending is the answer the confirm step shows and y sends.
func (s askState) pending() answer {
	action := s.choices[s.choice]
	a := answer{Graph: s.graph, Item: s.item, Action: action}
	words := strings.Fields(s.text)
	switch {
	case action == "merge" || action == "reply":
		a.Value = strings.TrimSpace(s.text)
	case action == "continue" && (s.item.Item == kindOverCap || s.item.Item == kindOverBudget):
		// checkText has already let it through, so an error here is a limit
		// left empty, which the confirm screen shows as nothing raised.
		r, note, _ := leadingRaise(s.item.Item, words)
		a.Raise, a.Note = r, strings.Join(note, " ")
	case action == "approve" && s.item.Item == kindRouteUndecided:
		if len(words) > 0 {
			a.Value, a.Note = words[0], strings.Join(words[1:], " ")
		}
	default:
		a.Note = strings.TrimSpace(s.text)
	}
	return a
}

// askLines is the panel the flow draws over the bottom rows, or nil when it
// is closed. Pure.
func askLines(s askState, items []inboxEntry, width int) []string {
	var out []string
	switch s.mode {
	case askClosed:
		return nil
	case askPanel:
		hint := "↑↓ select · enter go to node · n/esc close"
		if !s.readOnly {
			hint = "↑↓ select · enter go to node · a answer · n/esc close"
		}
		out = append(out, fmt.Sprintf("needs you: %d%s   %s", len(items), s.localNote, hint))
		if len(items) == 0 {
			out = append(out, "  nothing needs you")
		}
		ids := inboxIDs(items)
		for i, e := range items {
			mark := "  "
			if i == s.cursor {
				mark = "› "
			}
			out = append(out, mark+strings.Join(inboxFields(e, ids[i]), "  "))
		}
	case askPick:
		out = append(out, "answer "+itemLabel(s.item)+"   ↑↓ or 1-9 choose · enter next · esc cancel")
		if s.item.Cap != "" {
			out = append(out, "  now  "+clean(s.item.Cap))
		}
		for i, c := range s.choices {
			mark := "  "
			if i == s.choice {
				mark = "› "
			}
			out = append(out, fmt.Sprintf("%s%d %s", mark, i+1, clean(c)))
		}
	case askText:
		label, _ := textPrompt(s.item, s.choices[s.choice])
		out = append(out, "answer "+itemLabel(s.item)+": "+clean(s.choices[s.choice])+"   enter next · esc cancel")
		if s.item.Cap != "" {
			out = append(out, "  now  "+clean(s.item.Cap))
		}
		if hint := textHint(s.item, s.choices[s.choice]); hint != "" {
			out = append(out, "  "+hint)
		}
		out = append(out, label+": "+s.text+"▏")
	case askConfirm:
		a := s.pending()
		out = append(out, "confirm write: y sends it, any other key cancels")
		out = append(out, "  graph     "+clean(a.Graph))
		if a.Item.Type == "gate" {
			out = append(out, "  gate      "+clean(a.Item.Node)+"  ("+clean(a.Item.ID)+")")
			out = append(out, "  decision  "+clean(a.Action))
		} else {
			out = append(out, "  item      "+clean(a.Item.Item)+" "+clean(a.Item.ID)+" on "+clean(a.Item.Node))
			out = append(out, "  action    "+clean(a.Action))
			switch a.Action {
			case "merge":
				out = append(out, "  into      "+clean(a.Value))
			case "reply":
				out = append(out, "  text      "+clean(a.Value))
			case "approve":
				if a.Item.Item == kindRouteUndecided {
					out = append(out, "  profile   "+clean(a.Value))
				}
			case "continue":
				if a.Item.Cap != "" {
					out = append(out, "  now       "+clean(a.Item.Cap))
				}
				if !a.Raise.empty() {
					out = append(out, "  raise to  "+clean(a.Raise.String()))
				}
			}
		}
		note := a.Note
		if note == "" {
			note = "(none)"
		}
		out = append(out, "  note      "+clean(note))
	}
	for i := range out {
		out[i] = clip(out[i], width)
	}
	return out
}

func itemLabel(e inboxEntry) string {
	switch e.Type {
	case "gate":
		return "gate " + clean(e.Node)
	case "held":
		return "held " + clean(e.Node)
	}
	return clean(e.Item) + " on " + clean(e.Node)
}

// asker connects the pure flow to the running view: it owns the state, reads
// the needs-you list and runs a confirmed write off the frame loop.
type asker struct {
	mu    sync.Mutex
	st    askState
	needs *needsYou
	// submit sends one confirmed answer and returns the line to show. nil in
	// read-only mode, so no key sequence can reach a write.
	submit  func(answer) string
	say     func(string)
	jump    func(key string)
	refresh func()
	// run starts a write; `go` in the view, inline in tests.
	run func(func())
}

// key applies one key and reports whether the flow consumed it.
func (a *asker) key(k, selKey string) bool {
	items, _ := a.needs.snapshot()
	a.mu.Lock()
	st, eff := askUpdate(a.st, items, selKey, k)
	a.st = st
	a.mu.Unlock()
	if eff.say != "" && a.say != nil {
		a.say(eff.say)
	}
	if eff.jump != "" && a.jump != nil {
		a.jump(eff.jump)
	}
	if eff.write != nil && a.submit != nil {
		w := *eff.write
		run := a.run
		if run == nil {
			run = func(f func()) { go f() }
		}
		run(func() {
			line := a.submit(w)
			if a.say != nil {
				a.say(line)
			}
			if a.refresh != nil {
				a.refresh()
			}
		})
	}
	return !eff.pass
}

func (a *asker) lines(width int) []string {
	items, _ := a.needs.snapshot()
	a.mu.Lock()
	st := a.st
	a.mu.Unlock()
	if a.needs.isLocal() {
		st.localNote = " (worked out locally)"
	}
	return askLines(st, items, width)
}

// answerSubmitter sends through sendAnswer with its printed outcome captured,
// and returns that outcome as one status line: the service's answer, or its
// refusal.
func answerSubmitter(ctx context.Context, c *client) func(answer) string {
	return func(a answer) string {
		var out, errb bytes.Buffer
		env := &cliEnv{client: c, out: &out, errOut: &errb, fs: flag.NewFlagSet("watch", flag.ContinueOnError)}
		code := sendAnswer(ctx, env, a)
		text := out.String()
		if code != exitOK || strings.TrimSpace(text) == "" {
			text = errb.String() + text
		}
		return oneLine(text)
	}
}

// oneLine joins a command's printed lines into one status line.
func oneLine(s string) string {
	var parts []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, " · ")
}

// bellWriter rings the terminal bell on w; BEL draws nothing, so the frame
// diff is unaffected.
func bellWriter(w io.Writer) func() { return func() { io.WriteString(w, "\a") } }

// newWatchAsker builds the view's answer flow. In read-only mode it has no
// submitter, so even a confirmed answer goes nowhere.
func newWatchAsker(ctx context.Context, c *client, graphID string, v *view, needs *needsYou, refresh func()) *asker {
	a := &asker{
		st:      askState{graph: graphID, readOnly: watchReadOnly},
		needs:   needs,
		refresh: refresh,
		say: func(s string) {
			v.mu.Lock()
			v.say(clean(s), rgb{250, 190, 60})
			v.mu.Unlock()
		},
		jump: v.selectKey,
	}
	if !watchReadOnly {
		a.submit = answerSubmitter(ctx, c)
	}
	return a
}

// selectedKey is the key of the inspector's selected node, or "".
func (v *view) selectedKey() string {
	if v.insp == nil {
		return ""
	}
	v.insp.mu.Lock()
	id := v.insp.sel
	v.insp.mu.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	if g := v.nodes[id]; g != nil {
		return g.key
	}
	return ""
}

// selectKey moves the inspector's selection to the node with this key.
func (v *view) selectKey(key string) {
	v.mu.Lock()
	id := v.byKey[key]
	v.mu.Unlock()
	if id == "" || v.insp == nil {
		return
	}
	v.insp.mu.Lock()
	v.insp.sel = id
	if v.insp.open {
		v.insp.fetchLocked(id, false)
	}
	v.insp.mu.Unlock()
}
