package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

func init() {
	register("attend", "follow a graph and take your answers inline (writes only when you answer): attend [--poll secs] <graph>", runAttend)
	commandFlags["attend"] = func(fs *flag.FlagSet) {
		fs.Int("poll", 15, "seconds between inbox re-reads when the stream is quiet or unavailable")
	}
}

const attendUsage = "usage: graphwatch attend [--poll secs] <graph>"

const attendHelp = `<n> <action> [note...]   answer review item n with an action shown beside it (a row that lists none cannot be answered);
                        override needs a note; merge <id>, reply <text>, approve profile=<id> take a value
                        e.g. 2 rejudge | 3 keep | 3 merge <obs-id> | 4 dismiss | 5 retry | 6 reply <text>
<n> continue <cap> [note...]            a step over its cap: 120 raises the turn cap, $10 the dollar cap, both with
                        120 $10 (the current cap and usage are shown beside the item); an epoch over the token
                        budget takes the new budget: 7 continue 500000
<n> decide <decision> [note...]         decide gate n
list                                    show what needs you
help                                    this text
quit                                    leave (end of input also leaves)`

// attendIn is where answers are read from. It is a variable so a test can
// script it; input is line based on purpose, which works on every platform
// with no terminal mode.
var attendIn io.Reader = os.Stdin

func runAttend(ctx context.Context, env *cliEnv, args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(env.errOut, attendUsage)
		return exitUsage
	}
	graphID := args[0]
	poll, _ := strconv.Atoi(env.fs.Lookup("poll").Value.String())
	if poll <= 0 {
		fmt.Fprintln(env.errOut, "graphwatch: --poll must be a positive number of seconds")
		return exitUsage
	}
	// Numbers are given on first sight and never reused, so "2" still means
	// the same item after another one is answered.
	nums := map[string]int{}
	next := 0
	var current []inboxEntry
	numOf := func(e inboxEntry) int { return nums[e.Type+":"+e.ID] }

	// Every item not yet numbered is announced, whichever read finds it: one
	// that arrives while you are answering another must not wait for `list`.
	refresh := func() bool {
		read, err := collectInbox(ctx, env.client, graphID)
		if err != nil {
			reportError(env.errOut, err)
			return false
		}
		entries := read.Entries
		bell := false
		for _, e := range entries {
			k := e.Type + ":" + e.ID
			if _, seen := nums[k]; !seen {
				next++
				nums[k] = next
				printAttendItem(env.out, next, e)
				bell = true
			}
		}
		changed := len(entries) != len(current)
		current = entries
		if bell {
			fmt.Fprint(env.out, "\a")
		}
		if bell || changed {
			fmt.Fprintf(env.out, "%d need you%s\n", len(current), localSuffix(read))
		}
		return true
	}

	// The first read prints everything already waiting.
	read, err := collectInbox(ctx, env.client, graphID)
	if err != nil {
		return reportError(env.errOut, err)
	}
	entries := read.Entries
	if len(entries) == 0 {
		fmt.Fprintln(env.out, "nothing needs you"+localSuffix(read))
	}
	for _, e := range entries {
		next++
		nums[e.Type+":"+e.ID] = next
		printAttendItem(env.out, next, e)
	}
	current = entries
	if len(entries) > 0 {
		fmt.Fprintf(env.out, "\a%d need you%s\n", len(entries), localSuffix(read))
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Every stream event means re-read; the stream is only a clock. A
	// keepalive is not an event: it would re-read every list every few
	// seconds on a quiet graph. When the stream is refused or drops, the
	// ticker below still covers the same ground.
	wake := make(chan struct{}, 1)
	go env.client.streamFrom(ctx, graphID, "", wakeOn(wake), func(string) {})

	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(attendIn)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()

	tick := time.NewTicker(time.Duration(poll) * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return exitOK
		case <-wake:
			refresh()
		case <-tick.C:
			refresh()
		case line, ok := <-lines:
			if !ok {
				return exitOK
			}
			if !attendLine(ctx, env, graphID, line, current, numOf) {
				return exitOK
			}
			refresh()
		}
	}
}

// wakeOn is attend's stream callback: every event but a keepalive asks for
// one re-read, and a burst of events is one.
func wakeOn(wake chan<- struct{}) func(sseEvent) {
	return func(ev sseEvent) {
		if ev.Event == ":" {
			return
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// localSuffix marks a count that was worked out here, not read from the server.
func localSuffix(r inboxRead) string {
	if r.Local {
		return " (worked out locally: " + r.LocalWhy + ")"
	}
	return ""
}

func printAttendItem(w io.Writer, n int, e inboxEntry) {
	switch e.Type {
	case "gate":
		kind := "gate"
		if e.Why == "gate_held" {
			kind = "gate held by its decision, decide again:"
		}
		line := fmt.Sprintf("  %d  %s  %s  %s", n, kind, clean(e.Node), clean(e.Title))
		if len(e.Options) > 0 {
			line += " [" + clean(strings.Join(e.Options, " | ")) + "]"
		}
		fmt.Fprintln(w, line)
		return
	case "held":
		fmt.Fprintf(w, "  %d  held  %s  %s  [%s]\n", n, clean(e.Node), clean(e.Why), inAppNote)
		return
	}
	acts := reviewActionsNote(e)
	fmt.Fprintf(w, "  %d  %s  %s  %s  %s  [%s]\n", n, clean(kindLabel(e)), clean(e.Node), e.Age, clean(e.Detail), clean(acts))
	if e.Cap != "" {
		fmt.Fprintf(w, "       %s\n", clean(e.Cap))
	}
}

// reviewActionsNote is the bracketed part of a review row on screen: its
// actions, or what stands there when it has none.
func reviewActionsNote(e inboxEntry) string {
	switch {
	case len(e.Actions) > 0:
		return strings.Join(e.Actions, "|")
	case e.nothingResolves():
		return nothingNote
	}
	return inAppNote
}

// attendLine runs one line of input and reports false when the person quit.
func attendLine(ctx context.Context, env *cliEnv, graphID, line string, current []inboxEntry, numOf func(inboxEntry) int) bool {
	f := strings.Fields(line)
	if len(f) == 0 {
		return true
	}
	switch f[0] {
	case "quit", "exit", "q":
		return false
	case "help", "?":
		fmt.Fprintln(env.out, attendHelp)
		return true
	case "list", "ls":
		if len(current) == 0 {
			fmt.Fprintln(env.out, "nothing needs you")
		}
		for _, e := range current {
			printAttendItem(env.out, numOf(e), e)
		}
		return true
	}
	n, err := strconv.Atoi(f[0])
	if err != nil || len(f) < 2 {
		fmt.Fprintln(env.errOut, "not understood; type help")
		return true
	}
	var item *inboxEntry
	for i := range current {
		if numOf(current[i]) == n {
			item = &current[i]
		}
	}
	if item == nil {
		fmt.Fprintf(env.errOut, "no item %d\n", n)
		return true
	}
	// Answers go through sendAnswer, which the watch view's answer flow calls
	// too, so refusals read the same everywhere.
	switch {
	case item.nothingResolves():
		// Known from the list on screen; sendAnswer would also refuse it, from
		// a fresh read, but there is nothing to ask for.
		fmt.Fprintf(env.errOut, "item %d: %s\n", n, nothingNote)
	case item.Type == "review" && f[1] != "decide":
		// A row with no list sends any word to the service, which answers
		// invalid_action for a wrong one; a row that lists its actions is
		// refused by resolve for a word it leaves out. merge takes the target
		// id, reply takes the text.
		rest := f[2:]
		a := answer{Graph: graphID, Item: *item, Action: f[1], Note: strings.Join(rest, " ")}
		switch f[1] {
		case "merge":
			if len(rest) == 0 {
				fmt.Fprintln(env.errOut, "merge needs the observation id: "+strconv.Itoa(n)+" merge <id>")
				return true
			}
			a.Value, a.Note = rest[0], strings.Join(rest[1:], " ")
		case "reply":
			a.Value, a.Note = strings.Join(rest, " "), ""
		case "continue":
			// A step over its cap, or an epoch over its budget, needs the
			// raised limit; the words after it are the note.
			if item.Item == kindOverCap || item.Item == kindOverBudget {
				raise, note, err := leadingRaise(item.Item, rest)
				if err == nil && raise.empty() {
					err = fmt.Errorf("%d continue needs a limit: %s", n, raisePrompt(item.Item))
				}
				if err != nil {
					fmt.Fprintln(env.errOut, err)
					return true
				}
				a.Raise, a.Note = raise, strings.Join(note, " ")
			}
		case "approve":
			if item.Item == kindRouteUndecided {
				profile, note, ok := leadingProfile(rest)
				if !ok {
					fmt.Fprintf(env.errOut, "approve on a route_undecided item needs the profile: %d approve profile=<id> [note...]\n", n)
					return true
				}
				a.Value, a.Note = profile, strings.Join(note, " ")
			}
		}
		sendAnswer(ctx, env, a)
	case item.Type == "gate" && f[1] == "decide":
		if len(f) < 3 {
			fmt.Fprintln(env.errOut, "decide needs a decision")
			return true
		}
		if len(item.Options) > 0 && !contains(item.Options, f[2]) {
			fmt.Fprintf(env.errOut, "%q is not one of the options: %s\n", f[2], clean(strings.Join(item.Options, " | ")))
			return true
		}
		sendAnswer(ctx, env, answer{Graph: graphID, Item: *item, Action: f[2], Note: strings.Join(f[3:], " ")})
	case item.Type == "review":
		fmt.Fprintf(env.errOut, "item %d is a review item: %d <action> [note...] (%s)\n", n, n, clean(reviewActionsNote(*item)))
	case item.Type == "held":
		fmt.Fprintf(env.errOut, "item %d is held (%s) with no review item to answer: %s\n", n, clean(item.Why), inAppNote)
	default:
		fmt.Fprintf(env.errOut, "item %d is a gate: %d decide <decision> [note...]\n", n, n)
	}
	return true
}

// answer is one person's answer to one needs-you item. For a gate Action is
// the decision; for a review item it is the action, and Value carries what
// merge (the target observation), reply (the text) and approve on a
// route_undecided item (the profile id) take.
type answer struct {
	Graph  string
	Item   inboxEntry
	Action string
	Value  string
	Note   string
	// Raise is the limit a continue raises (node_over_cap, graph_over_budget).
	Raise raise
}

// sendAnswer records an answer through runDecide or runResolve, the code
// behind the decide and resolve commands. attend and the watch view both call
// it; it is the only way either writes.
func sendAnswer(ctx context.Context, env *cliEnv, a answer) int {
	if a.Item.Type == "gate" {
		return runDecide(ctx, noteEnv(env, a.Note), []string{a.Graph, a.Item.ID, a.Action})
	}
	args := []string{a.Graph, a.Item.ID, a.Action}
	switch a.Action {
	case "merge":
		args = append(args, "--into", a.Value)
	case "reply":
		args = append(args, "--text", a.Value)
	case "approve":
		if a.Item.Item == kindRouteUndecided {
			args = append(args, "--profile", a.Value)
		}
	case "continue":
		if a.Raise.MaxTurns != nil {
			args = append(args, "--max-turns", strconv.FormatInt(*a.Raise.MaxTurns, 10))
		}
		if a.Raise.MaxUSD != nil {
			args = append(args, "--max-usd", formatFloat(*a.Raise.MaxUSD))
		}
		if a.Raise.TokenBudget != nil {
			args = append(args, "--token-budget", strconv.FormatInt(*a.Raise.TokenBudget, 10))
		}
	}
	return runResolve(ctx, noteEnv(env, a.Note), args)
}

// noteEnv copies env with a flag set that carries the note, which is where
// runResolve and runDecide read it from.
func noteEnv(env *cliEnv, note string) *cliEnv {
	fs := flag.NewFlagSet("attend", flag.ContinueOnError)
	fs.String("note", note, "")
	cp := *env
	cp.fs = fs
	return &cp
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
