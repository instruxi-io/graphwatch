package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// headerState is the plan-level state the header shows. A nil pointer or map
// means that part is unknown (never fetched, or its last fetch failed) and its
// segment is simply left out.
type headerState struct {
	Counts map[string]int // by_work_state of the summary, as sent: a state the server did not send is not shown
	// Held is the length of the frontier's held list (what nothing can run
	// until a person answers); nil when the server sends no held list.
	Held       *int
	Review     *int // open review items: they need a person; most hold nothing
	Epoch      *int // current epoch
	Epochs     *int // epochs so far; Epoch of Epochs when replayed
	Completed  *int // epochs that ran to the end (a manual reset is not one)
	Scheduled  *int // the loop's max_epochs; nil when there is no cap
	Looping    bool // the graph has a loop
	Recruiting *recruitingInfo
	Stream     string // live | reconnecting | reset | "" (unknown)
	Cursor     string // last frame id, seq@snapshot
}

// headerCountOrder is the order the header names the work_states in; a state
// not listed here follows, alphabetically. The labels are the server's words
// with spaces.
var headerCountOrder = []string{
	"looking_for_work", "claimed", "looking_for_validation", "looking_for_arbitration", "not_yet_available", "finished",
}

// countParts is the held count and the work_state counts the server sent,
// held first so a narrow header keeps it. A zero is left out: it says
// nothing and costs width. The summary's own "held" (if a server sends one)
// is shown only when the frontier gave no held list.
func countParts(s headerState) []string {
	var parts []string
	if s.Held != nil {
		parts = append(parts, fmt.Sprintf("%d held", *s.Held))
	}
	keys := make([]string, 0, len(s.Counts))
	for k := range s.Counts {
		if k == "held" && s.Held != nil {
			continue
		}
		keys = append(keys, k)
	}
	rank := func(k string) int {
		for i, o := range headerCountOrder {
			if o == k {
				return i
			}
		}
		return len(headerCountOrder)
	}
	sort.Slice(keys, func(i, j int) bool {
		if ri, rj := rank(keys[i]), rank(keys[j]); ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		if n := s.Counts[k]; n != 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, strings.ReplaceAll(k, "_", " ")))
		}
	}
	return parts
}

// cursorSeq is the seq part of a seq@snapshot cursor.
func cursorSeq(cur string) string {
	seq, _, _ := strings.Cut(cur, "@")
	return seq
}

// headerLine is one line, at most width runes, of the plan-level overlays.
// Pure: the view hands it a snapshot and draws the result.
func headerLine(s headerState, width int) string {
	var segs []string
	if s.Epoch != nil {
		seg := fmt.Sprintf("epoch %d", *s.Epoch)
		switch {
		case s.Scheduled != nil: // a capped loop: where it is, of how many it will run
			seg += fmt.Sprintf(" of %d", *s.Scheduled)
		case s.Epochs != nil && *s.Epochs > *s.Epoch: // replaying an older epoch
			seg += fmt.Sprintf(" of %d", *s.Epochs)
		}
		if s.Completed != nil && (s.Scheduled != nil || s.Looping || *s.Completed > 0) {
			seg += fmt.Sprintf(" · %d completed", *s.Completed)
		}
		if s.Looping && s.Scheduled == nil {
			seg += " · looping, no cap"
		}
		segs = append(segs, seg)
	}
	if parts := countParts(s); len(parts) > 0 {
		segs = append(segs, strings.Join(parts, " · "))
	}
	if s.Review != nil {
		// Not "held": held is the frontier's count above. Most review items
		// (observation dedupe, contradictions) block nothing.
		segs = append(segs, strconv.Itoa(*s.Review)+" to review")
	}
	if r := s.Recruiting; r != nil {
		if r.Recruiting.Open {
			segs = append(segs, fmt.Sprintf("recruiting %s (max %d)", r.Recruiting.Audience, r.Recruiting.MaxParallel))
		} else {
			segs = append(segs, "not recruiting")
		}
	}
	switch s.Stream {
	case "live":
		if seq := cursorSeq(s.Cursor); seq != "" {
			segs = append(segs, "live seq "+seq)
		} else {
			segs = append(segs, "live")
		}
	case "reconnecting", "reset":
		segs = append(segs, s.Stream)
	}
	line := strings.Join(segs, "  │  ")
	if r := []rune(line); width > 0 && len(r) > width {
		line = string(r[:width])
	}
	return line
}

// overlays holds the header's state under its own lock, so a slow optional
// fetch never blocks a frame.
type overlays struct {
	mu sync.Mutex
	st headerState
}

func (o *overlays) snapshot() headerState {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.st
}

func (o *overlays) set(f func(*headerState)) { o.mu.Lock(); f(&o.st); o.mu.Unlock() }

// stream records a stream frame's id and the link state it implies.
func (o *overlays) stream(ev sseEvent) {
	o.set(func(s *headerState) {
		switch ev.Event {
		case ":":
			return
		case "reset":
			s.Stream = "reset"
			return
		}
		if ev.ID != "" {
			s.Cursor = ev.ID
		}
		s.Stream = "live"
	})
}

func (o *overlays) link(status string) {
	o.set(func(s *headerState) {
		switch {
		case status == "live": // the first frame after a (re)connect
			s.Stream = "live"
		case status == "reconnecting":
			s.Stream = "reconnecting"
		case strings.HasPrefix(status, "refused"):
			s.Stream = ""
		}
	})
}

// lastEpoch is the highest epoch number listed; 0 for none.
func lastEpoch(es []apiEpoch) int {
	hi := 0
	for _, e := range es {
		hi = max(hi, e.Epoch)
	}
	return hi
}

// currentEpoch is the last epoch listed as current, else the highest one.
func currentEpoch(es []apiEpoch) int {
	cur := 0
	for _, e := range es {
		if e.Current {
			cur = e.Epoch
		}
	}
	if cur == 0 {
		return lastEpoch(es)
	}
	return cur
}

// completedEpochs counts the epochs that ran to the end. An epoch also ends
// when someone resets the graph by hand, and that is not a completion, so an
// ended epoch counts only when every one of its nodes was done or the loop
// itself started the next one (start_reason loop_completion). The current
// epoch counts once a terminal graph has nothing left to do (it sits in its
// cooldown, or it was the last one scheduled).
func completedEpochs(es []apiEpoch, g apiGraph) int {
	byNum := map[int]apiEpoch{}
	for _, e := range es {
		byNum[e.Epoch] = e
	}
	n := 0
	for _, e := range es {
		switch {
		case e.Current:
			if g.Lifecycle == "terminal" && g.Idle {
				n++
			}
		case e.Stats != nil && e.Stats.Nodes > 0 && e.Stats.Done >= e.Stats.Nodes, byNum[e.Epoch+1].StartReason == "loop_completion":
			n++
		}
	}
	return n
}

// needs takes the held and review counts from a needs-you read (startNeeds),
// the same read the badge and the panel show.
func (o *overlays) needs(r inboxRead) {
	o.set(func(s *headerState) {
		review := r.Review
		s.Review = &review
		s.Held = nil
		if !r.Local {
			held := r.Held
			s.Held = &held
		}
	})
}

// refresh re-reads every segment but held and review (needs sets those); each
// failure clears only its own segment. All reads are GETs.
func (o *overlays) refresh(ctx context.Context, c *client, graphID string) {
	counts, err := c.workStateCounts(ctx, graphID)
	if err != nil {
		counts = nil
	}
	var epoch, epochs, completed, scheduled *int
	var looping bool
	g, gerr := c.graph(ctx, graphID)
	if gerr == nil && g.Loop != nil && g.Loop.On != "" {
		looping, scheduled = true, g.Loop.MaxEpochs
	}
	if es, err := c.epochs(ctx, graphID); err == nil && len(es) > 0 {
		hi, cur := lastEpoch(es), currentEpoch(es)
		epoch, epochs = &cur, &hi
		if gerr == nil {
			n := completedEpochs(es, g)
			completed = &n
		}
	}
	var rec *recruitingInfo
	if r, err := c.recruiting(ctx, graphID); err == nil {
		rec = &r
	}
	o.set(func(s *headerState) {
		s.Counts, s.Epoch, s.Epochs, s.Recruiting = counts, epoch, epochs, rec
		s.Completed, s.Scheduled, s.Looping = completed, scheduled, looping
	})
}

// overlayMinGap keeps event-driven refreshes from outrunning the poll.
const overlayMinGap = 2 * time.Second

// noOverlays is the --no-overlays flag.
var noOverlays bool

// startOverlays refreshes the header on the shared safety poll (pacer) and, through the
// returned poke, on stream events, no more often than overlayMinGap.
func startOverlays(ctx context.Context, c *client, graphID string, o *overlays, tick <-chan struct{}) (poke func()) {
	kick := make(chan struct{}, 1)
	go func() {
		for {
			o.refresh(ctx, c, graphID)
			select {
			case <-ctx.Done():
				return
			case <-kick:
				select {
				case <-ctx.Done():
					return
				case <-time.After(overlayMinGap):
				}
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
