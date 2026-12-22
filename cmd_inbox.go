package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

func init() {
	register("inbox", "list everything that needs a person: open review items, gates to decide and held steps: inbox <graph> [--json] [--watch secs] [--kind review|gate|held]", runInbox)
	commandNotes["inbox"] = "  --watch secs\n    \tre-read every secs seconds (a whole number, 1 or more) and print only changes: + for a new item, - for one that is gone; not valid with --json\n" +
		"  --kind review|gate|held\n    \tlist only open review items, only gates to decide (ready or held by their decision), or only held steps with no review item; any other value exits 2\n"
	register("resolve", "answer a review item (a write): resolve <graph> <item> <action> [--note text] [--into id] [--text reply] [--profile id] [--max-turns n] [--max-usd x] [--token-budget n]", runResolve)
	commandFlags["resolve"] = func(fs *flag.FlagSet) {
		fs.String("note", "", "why; required for override")
		fs.String("into", "", "merge: the observation to merge into")
		fs.String("text", "", "reply: the answer text")
		fs.String("profile", "", "approve on route_undecided: the profile id (the hosted service's)")
		fs.String("max-turns", "", "continue on a step over its cap: the raised turn cap, a whole number of 1 or more")
		fs.String("max-usd", "", "continue on a step over its cap: the raised dollar cap, above 0")
		fs.String("token-budget", "", "continue on a graph over its token budget (Graph Watch Lite): the new budget, above the tokens used")
	}
}

const (
	inboxUsage = "usage: graphwatch inbox <graph> [--json] [--watch secs] [--kind review|gate|held]"
)

const resolveUsage = "usage: graphwatch resolve <graph> <item> <action> [--note text] [--into id] [--text reply] [--profile id] [--max-turns n] [--max-usd x] [--token-budget n]"

// resolveHelp groups the kinds by the words they take. Display only: the
// service decides what is valid and answers 400 invalid_action otherwise.
// A row that lists its own actions is the exception: a word it does not list
// is refused here, and a row that lists none is refused for any word.
const resolveHelp = `
actions, by review item kind (the service decides; a wrong word prints its 400):
  judge holds and verdicts   approve, reject, accept, rejudge (ask the judges again)
  observations, contradictions   keep, merge --into <id>, discard; keep_a, keep_b, keep_both
  uncertain outputs          dismiss
  decided validations        override (--note required)
  exhausted rejections       retry, approve
  blocked landings           retry
  a2a input required         reply --text <answer>, fail
  undecided routes           approve --profile <id>, reject
  steps over their cap       continue --max-turns <n> and/or --max-usd <usd>, split
  graphs over budget         continue --token-budget <n>, dismiss (Graph Watch Lite)
an item's own row says which of these resolve it now when the server lists them (inbox shows them)
<item> is the id inbox shows, a unique prefix of at least 4 characters of it (with or without the kind in front), or the whole id
`

// inboxEntry is one line of the inbox, shaped for both the table and --json.
type inboxEntry struct {
	Type    string   `json:"type"`                // "review", "gate" or "held"
	ID      string   `json:"id"`                  // review item id, or the gate's or held node's id
	Kind    string   `json:"kind"`                // same as Type
	Item    string   `json:"item_kind,omitempty"` // the review item's own kind, e.g. verdict_pending
	Node    string   `json:"node"`
	Title   string   `json:"title,omitempty"`
	Detail  string   `json:"detail,omitempty"`
	Options []string `json:"options,omitempty"`
	// Actions are what resolves a review item (actionsFor): the row's own,
	// else its kind's. nil is a kind graphwatch does not know; non-nil and
	// empty is a row that lists none, which nothing resolves now.
	Actions []string `json:"actions,omitempty"`
	// Why is the frontier's reason a node is held: gate_held on a gate held
	// by its decision, needs_review or over_cap on a "held" entry.
	Why string `json:"held_why,omitempty"`
	// Cap is the limit an over-cap or over-budget item went over and what was
	// used against it, in one line, so a person sees it before raising it.
	Cap string `json:"cap,omitempty"`
	Age string `json:"age"`
	// over is an over-cap row's block as read, kept so the answer flow can
	// tell a cap that is not raised before it asks to confirm. Never marshalled.
	over *apiOverCap
}

// verdictDetail summarises the vote tally and the weakest criterion when the
// item carries them, and says nothing when it does not.
func verdictDetail(v *apiVerdictRef) string {
	if v == nil {
		return ""
	}
	var parts []string
	if v.Validation != nil && v.Validation.Tally != nil {
		t := v.Validation.Tally
		parts = append(parts, fmt.Sprintf("votes %d+ %d- %d?", t.Accept, t.Reject, t.Undecided))
	}
	if len(v.Criteria) > 0 {
		w := 0
		for i, c := range v.Criteria {
			if c.Noul < v.Criteria[w].Noul {
				w = i
			}
		}
		parts = append(parts, fmt.Sprintf("weakest %.2f %q", v.Criteria[w].Noul, truncate(v.Criteria[w].Text, 24)))
	}
	return strings.Join(parts, "; ")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "..."
}

// inboxRead is one read of what needs a person (plan section 5.2): every open
// review row, every gate on the frontier, every held gate, and every other
// held node that has no open review row. Its length is the number shown
// everywhere: the inbox, attend, the watch view's badge, panel and header.
type inboxRead struct {
	Entries []inboxEntry
	// Local is true when the server gave no held list (an older server, one
	// that does not serve the frontier, or a graph that is not a dag, which has
	// no frontier): the ready gates were then worked out here from statuses
	// and edges, and held gates cannot be seen. LocalWhy says which.
	Local    bool
	LocalWhy string
	// Held is the length of the frontier's held list; -1 when Local.
	Held int
	// HeldBy is the frontier's held list by node id (the reason), which the
	// picture draws; nil when Local.
	HeldBy map[string]string
	// Review is how many entries are open review rows.
	Review int
}

// Why a list was worked out here (inboxRead.LocalWhy).
const (
	localNoHeld = "this server sends no held list"
	localNotDag = "this graph is not a dag and has no frontier"
)

// localNote is the footer that says the list was not the server's.
func localNote(r inboxRead) string {
	return "worked out locally: " + r.LocalWhy + ", so a gate held by its decision is not shown"
}

// collectInbox reads what needs a person once. attend, the inbox and the watch
// view all call it, so they cannot disagree. Reads only.
func collectInbox(ctx context.Context, c *client, graphID string) (inboxRead, error) {
	items, err := c.reviewItems(ctx, graphID)
	if err != nil {
		return inboxRead{}, err
	}
	fr, err := c.frontier(ctx, graphID)
	why := localNoHeld
	switch {
	case err == nil, frontierMissing(err):
	case frontierNotAcyclic(err):
		why = localNotDag
	default:
		return inboxRead{}, err
	}
	if err != nil || !fr.HeldSent {
		return collectLocal(ctx, c, graphID, items, why)
	}
	read := inboxRead{Held: len(fr.Held), HeldBy: heldMap(fr)}
	keys := map[string]string{}
	for _, n := range fr.Data {
		keys[n.ID] = n.Key
	}
	for _, h := range fr.Held {
		keys[h.NodeID] = h.Key
	}
	reviewed := map[string]bool{} // nodes with an open review row
	for _, it := range items {
		if !it.open() {
			continue
		}
		reviewed[it.NodeID] = true
		read.Entries = append(read.Entries, reviewEntry(it, keys))
	}
	read.Review = len(read.Entries)
	listed := map[string]bool{}
	for _, n := range fr.Data {
		if n.Type == "gate" && !listed[n.ID] {
			listed[n.ID] = true
			read.Entries = append(read.Entries, gateEntry(n, ""))
		}
	}
	for _, h := range fr.Held {
		if h.Why != "gate_held" || listed[h.NodeID] {
			continue
		}
		listed[h.NodeID] = true
		// The held list names the gate; its question and options are on the node.
		n, err := c.nodeFull(ctx, graphID, h.NodeID)
		if err != nil {
			if ctx.Err() != nil {
				return inboxRead{}, err
			}
			n = apiNodeFull{ID: h.NodeID, Key: h.Key, Type: "gate"}
		}
		if n.Key == "" {
			n.Key = h.Key
		}
		read.Entries = append(read.Entries, gateEntry(n, h.Why))
	}
	for _, h := range fr.Held {
		if h.Why == "gate_held" || listed[h.NodeID] || reviewed[h.NodeID] {
			continue
		}
		listed[h.NodeID] = true
		read.Entries = append(read.Entries, inboxEntry{Type: "held", Kind: "held", ID: h.NodeID, Node: h.Key, Why: h.Why,
			Detail: "held (" + h.Why + ") with no review item; " + inAppNote, Age: "-"})
	}
	return read, nil
}

// inAppNote is what an item graphwatch cannot answer says instead of actions.
const inAppNote = "answer this one in the app, or update graphwatch"

// collectLocal is the list for a server that sends no held list: the open
// review rows and the gates worked out here from statuses and the graph's own
// dependency edge type. why is the reason, for the footer.
func collectLocal(ctx context.Context, c *client, graphID string, items []apiReviewItem, why string) (inboxRead, error) {
	nodes, err := c.nodesFull(ctx, graphID)
	if err != nil {
		return inboxRead{}, err
	}
	edges, err := c.edges(ctx, graphID)
	if err != nil {
		return inboxRead{}, err
	}
	edgeType := "requires" // the server's default when a graph names none
	if g, err := c.graph(ctx, graphID); err == nil && g.DependencyEdgeType != "" {
		edgeType = g.DependencyEdgeType
	}
	keys := map[string]string{}
	for _, n := range nodes {
		keys[n.ID] = n.Key
	}
	read := inboxRead{Local: true, LocalWhy: why, Held: -1}
	for _, it := range items {
		if it.open() {
			read.Entries = append(read.Entries, reviewEntry(it, keys))
		}
	}
	read.Review = len(read.Entries)
	for _, g := range gatesAwaitingDecision(nodes, edges, edgeType) {
		read.Entries = append(read.Entries, gateEntry(g, ""))
	}
	return read, nil
}

// reviewEntry is one open review row as the inbox shows it.
func reviewEntry(it apiReviewItem, keys map[string]string) inboxEntry {
	key := it.NodeKey
	if key == "" {
		key = keys[it.NodeID]
	}
	detail := verdictDetail(it.Verdict)
	for _, d := range []string{it.Reason, it.Title, overCapReason(it)} {
		if detail == "" {
			detail = d
		}
	}
	return inboxEntry{Type: "review", Kind: "review", ID: it.ID, Item: it.Kind, Node: key, Title: it.Title, Detail: detail,
		Actions: actionsFor(it), Cap: capSummary(it), Age: age(it.CreatedAt), over: it.OverCap}
}

func overCapReason(it apiReviewItem) string {
	if it.OverCap == nil {
		return ""
	}
	return it.OverCap.Reason
}

// gateEntry is a gate a person decides: one on the frontier, or one held by
// its decision (why gate_held), which is decided again the same way.
func gateEntry(n apiNodeFull, why string) inboxEntry {
	return inboxEntry{Type: "gate", Kind: "gate", ID: n.ID, Node: n.Key, Title: n.Title, Options: gateOptions(n), Why: why, Age: "-"}
}

func runInbox(ctx context.Context, env *cliEnv, args []string) int {
	// --json is a global flag; accept it after the graph argument too.
	var pos []string
	watch := time.Duration(0)
	kind := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--json" || a == "-json" {
			env.json = true
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		if name == "--kind" || name == "-kind" {
			if !hasVal {
				if i+1 >= len(args) {
					fmt.Fprintln(env.errOut, "--kind must be review, gate or held")
					return exitUsage
				}
				i++
				val = args[i]
			}
			if val != "review" && val != "gate" && val != "held" {
				fmt.Fprintln(env.errOut, "--kind must be review, gate or held")
				return exitUsage
			}
			kind = val
			continue
		}
		if name == "--watch" || name == "-watch" {
			if !hasVal {
				if i+1 >= len(args) {
					fmt.Fprintln(env.errOut, "graphwatch: --watch needs a number of seconds")
					return exitUsage
				}
				i++
				val = args[i]
			}
			secs, err := strconv.Atoi(val)
			if err != nil || secs < 1 {
				fmt.Fprintf(env.errOut, "graphwatch: --watch wants a whole number of seconds, 1 or more, got %q\n", val)
				return exitUsage
			}
			watch = time.Duration(secs) * time.Second
			continue
		}
		pos = append(pos, a)
	}
	if watch > 0 && env.json {
		fmt.Fprintln(env.errOut, "graphwatch: --watch prints text lines and cannot be combined with --json")
		return exitUsage
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.errOut, inboxUsage)
		return exitUsage
	}
	graphID := pos[0]
	read, err := collectInbox(ctx, env.client, graphID)
	entries := read.Entries
	if err != nil {
		if graphNotFound(err) {
			fmt.Fprintf(env.errOut, "graphwatch: no graph %s\n", graphID)
			return exitRuntime
		}
		return reportError(env.errOut, err)
	}
	// Ids read as the shortest prefix unique among every row of this list, not
	// only among the rows --limit leaves, so one shown never fits a row that
	// was cut.
	all := filterKind(entries, kind)
	entries = firstEntries(all, env.limit)
	if env.json {
		if entries == nil {
			entries = []inboxEntry{}
		}
		if err := renderJSON(env.out, entries); err != nil {
			return reportError(env.errOut, err)
		}
		return exitOK
	}
	if len(entries) == 0 {
		fmt.Fprintln(env.out, "nothing needs you")
		if read.Local {
			fmt.Fprintln(env.out, localNote(read))
		}
		if watch > 0 {
			return watchInbox(ctx, env, graphID, kind, all, watch)
		}
		return exitOK
	}
	rows := make([][]string, len(entries))
	ids := inboxIDs(all)
	for i, e := range entries {
		rows[i] = append([]string{fmt.Sprint(i + 1)}, inboxFields(e, ids[i])...)
	}
	for i, e := range entries {
		rows[i] = append(rows[i], clean(entryActions(e)))
	}
	env.table([]string{"#", "KIND", "ID", "NODE", "AGE", "DETAIL", "ACTIONS"}, rows)
	fmt.Fprintln(env.out, "\nanswer a review item: graphwatch resolve <graph> <item> <action>  (actions are listed per item)\ndecide a gate:        graphwatch decide <graph> <node> <decision>  (a held gate is decided again)")
	if read.Local {
		fmt.Fprintln(env.out, localNote(read))
	}
	if watch > 0 {
		return watchInbox(ctx, env, graphID, kind, all, watch)
	}
	return exitOK
}

// firstEntries is the first limit entries, or all of them when limit is 0.
func firstEntries(entries []inboxEntry, limit int) []inboxEntry {
	if limit > 0 && len(entries) > limit {
		return entries[:limit]
	}
	return entries
}

// entryActions is the ACTIONS cell: a review item's actions, "decide" for a
// gate, and the pointer to the app for anything graphwatch cannot answer (or
// that nothing resolves now).
func entryActions(e inboxEntry) string {
	switch {
	case e.Type == "gate":
		return "decide"
	case e.Type == "review" && len(e.Actions) > 0:
		return strings.Join(e.Actions, "|")
	case e.nothingResolves():
		return "none now: in the app"
	}
	return "in the app"
}

// filterKind keeps only entries of one kind; an empty kind keeps everything.
func filterKind(entries []inboxEntry, kind string) []inboxEntry {
	if kind == "" {
		return entries
	}
	var out []inboxEntry
	for _, e := range entries {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// inboxIDs is the ID column for entries: what each id is shown as, which is
// the shortest prefix unique among them (ids.go). Every view that lists
// entries takes its ids from here, so the same item reads the same in the
// inbox, the attend list and the watch panel.
func inboxIDs(entries []inboxEntry) []string {
	rows := make([]idRow, len(entries))
	for i, e := range entries {
		rows[i] = idRow{id: e.ID}
		if e.Type == "review" {
			rows[i].kind = e.Item // the KIND column says it
		}
	}
	return tableIDs(rows)
}

// inboxFields is the KIND, ID, NODE, AGE and DETAIL columns of one entry; id
// is the ID column's text (inboxIDs).
func inboxFields(e inboxEntry, id string) []string {
	detail := e.Detail
	if e.Type == "gate" {
		detail = e.Title
		if len(e.Options) > 0 {
			detail += " [" + strings.Join(e.Options, " | ") + "]"
		}
		if e.Why == "gate_held" {
			detail = strings.TrimSpace("held by its decision: decide again. " + detail)
		}
	}
	return []string{clean(kindLabel(e)), clean(id), clean(e.Node), e.Age, clean(detail)}
}

// kindLabel is the KIND column: a review item's own kind, else gate or held.
func kindLabel(e inboxEntry) string {
	if e.Item != "" {
		return e.Item
	}
	return e.Kind
}

// watchInbox follows the inbox after the first listing: every interval it
// re-reads and prints only what changed. It returns exitOK when ctx ends
// (Ctrl-C or SIGTERM), because stopping a watch is how it is meant to end.
func watchInbox(ctx context.Context, env *cliEnv, graphID, kind string, first []inboxEntry, interval time.Duration) int {
	t := time.NewTicker(interval)
	defer t.Stop()
	fetch := func(ctx context.Context) ([]inboxEntry, error) {
		read, err := collectInbox(ctx, env.client, graphID)
		return filterKind(read.Entries, kind), err
	}
	followInbox(ctx, env.out, env.errOut, first, env.limit, fetch, t.C, time.Now)
	return exitOK
}

// followInbox is the loop behind watchInbox, with the ticker, the clock and
// the fetch injected so a test drives it without waiting. Items are matched by
// type and id, not by their printed line, because the AGE column changes every
// minute and would otherwise read as one item leaving and another arriving.
// first and what fetch returns are whole lists; limit (0: no limit) is how
// many of each are followed and printed, while ids still read as unique among
// the whole list, so one printed never fits an item that was cut.
func followInbox(ctx context.Context, out, errOut io.Writer, first []inboxEntry, limit int, fetch func(context.Context) ([]inboxEntry, error), ticks <-chan time.Time, now func() time.Time) {
	identity := func(e inboxEntry) string { return e.Type + " " + e.ID }
	prevAll, prev := first, firstEntries(first, limit)
	known := map[string]inboxEntry{}
	for _, e := range prev {
		known[identity(e)] = e
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
		curAll, err := fetch(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			// A failed refresh is not a change; say so and try again next tick.
			fmt.Fprintf(errOut, "%s refresh failed: %v\n", now().Format("15:04:05"), err)
			continue
		}
		cur := firstEntries(curAll, limit)
		stamp := now().Format("15:04:05")
		// Ids read as the shortest prefix unique among everything this pass
		// could print: the items that arrived and the ones that left, cut or not.
		all := append(append([]inboxEntry(nil), curAll...), prevAll...)
		shown := map[string]string{}
		for i, id := range inboxIDs(all) {
			shown[identity(all[i])] = id
		}
		line := func(e inboxEntry) string { return strings.Join(inboxFields(e, shown[identity(e)]), "  ") }
		next := map[string]inboxEntry{}
		var buf strings.Builder
		rang := false
		for _, e := range cur {
			next[identity(e)] = e
			if _, ok := known[identity(e)]; !ok {
				fmt.Fprintf(&buf, "%s + %s\n", stamp, line(e))
				rang = true
			}
		}
		for _, e := range prev {
			if _, ok := next[identity(e)]; !ok {
				fmt.Fprintf(&buf, "%s - %s\n", stamp, line(e))
			}
		}
		if rang {
			buf.WriteString("\a")
		}
		io.WriteString(out, buf.String())
		known, prev, prevAll = next, cur, curAll
	}
}

func runResolve(ctx context.Context, env *cliEnv, args []string) int {
	fs := flag.NewFlagSet("resolve", flag.ContinueOnError)
	fs.SetOutput(env.errOut)
	fs.Usage = func() {
		fmt.Fprint(env.errOut, resolveUsage+resolveHelp)
	}
	note := fs.String("note", "", "")
	into := fs.String("into", "", "")
	text := fs.String("text", "", "")
	profile := fs.String("profile", "", "")
	maxTurns := fs.String("max-turns", "", "")
	maxUSD := fs.String("max-usd", "", "")
	tokenBudget := fs.String("token-budget", "", "")
	for name, dst := range map[string]*string{"note": note, "into": into, "text": text, "profile": profile,
		"max-turns": maxTurns, "max-usd": maxUSD, "token-budget": tokenBudget} {
		if f := env.fs.Lookup(name); f != nil && f.Value.String() != "" {
			*dst = f.Value.String()
		}
	}
	// Flags may follow the positional arguments.
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return exitOK
			}
			return exitUsage
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	if len(pos) != 3 {
		fmt.Fprintln(env.errOut, resolveUsage)
		return exitUsage
	}
	graphID, want, action := pos[0], pos[1], pos[2]
	if strings.HasPrefix(action, "-") {
		fmt.Fprintf(env.errOut, "graphwatch: %q is not an action\n%s\n", action, resolveUsage)
		return exitUsage
	}
	if action == "override" && strings.TrimSpace(*note) == "" {
		fmt.Fprintln(env.errOut, "graphwatch: override needs a reason: pass --note text")
		return exitUsage
	}
	rs, err := raiseFlags{turns: *maxTurns, usd: *maxUSD, tokens: *tokenBudget}.parse()
	if err != nil {
		fmt.Fprintln(env.errOut, "graphwatch: "+err.Error())
		return exitUsage
	}
	if !rs.empty() && action != "continue" {
		fmt.Fprintf(env.errOut, "graphwatch: --max-turns, --max-usd and --token-budget raise a limit for continue, not %s\n", action)
		return exitUsage
	}

	items, err := env.client.reviewItems(ctx, graphID)
	if err != nil {
		return reportError(env.errOut, err)
	}
	found, code := pickReviewItem(env.errOut, items, graphID, want)
	if found == nil {
		return code
	}
	if msg := listRefusal(graphID, *found, action, *into != ""); msg != "" {
		fmt.Fprintf(env.errOut, "graphwatch: %s\n", msg)
		return exitUsage
	}
	if action == "continue" {
		if (found.Kind == kindOverCap && rs.TokenBudget != nil) || (found.Kind == kindOverBudget && (rs.MaxTurns != nil || rs.MaxUSD != nil)) {
			fmt.Fprintf(env.errOut, "graphwatch: %s is a %s item; %s\n", clean(found.ID), found.Kind, raiseUsage(found.Kind))
			return exitUsage
		}
		// A continue the server would refuse for want of a raised limit is
		// refused here before anything is sent: in the server's own sentence
		// when the figure is missing, in ours (which says what to go above)
		// when it is given but does not raise the cap in force.
		if msg := continueRefusal(*found, rs); msg != "" {
			fmt.Fprintf(env.errOut, "graphwatch: %s\n", msg)
			if rs.empty() {
				fmt.Fprintf(env.errOut, "  %s\n", raiseUsage(found.Kind))
			}
			return exitUsage
		}
	}

	resp, err := env.client.resolveReview(ctx, graphID, found.ID, resolveRequest{Action: action, Note: *note, Into: *into, Text: *text,
		ProfileID: *profile, MaxTurns: rs.MaxTurns, MaxUSD: rs.MaxUSD, TokenBudget: rs.TokenBudget})
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			switch {
			case ae.status == 400 && ae.code == "invalid_action":
				msg := ae.detail
				if msg == "" {
					msg = ae.msg
				}
				takes := strings.Join(actionsFor(*found), "|")
				if takes == "" {
					takes = "graphwatch does not know this kind; " + inAppNote
				}
				fmt.Fprintf(env.errOut, "graphwatch: 400 invalid_action: %s (item kind: %s; takes: %s)\n", msg, found.Kind, takes)
				return exitRuntime
			case ae.status == 403:
				fmt.Fprintln(env.errOut, "you are not an arbitrator on this graph")
				return exitRuntime
			case ae.status == 409 && ae.code == "validation_not_decided":
				msg := ae.detail
				if msg == "" {
					msg = ae.msg
				}
				fmt.Fprintln(env.errOut, msg)
				return exitRuntime
			}
		}
		return reportError(env.errOut, err)
	}

	// The resolution does not list what it released, so read the node and the
	// nodes that require it back and show what the service now holds.
	nodes, nerr := env.client.nodesFull(ctx, graphID)
	edges, eerr := env.client.edges(ctx, graphID)
	byID := map[string]apiNodeFull{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	var deps []apiNodeFull
	if nerr == nil && eerr == nil {
		// A requires edge points from the dependent to its prerequisite.
		for _, e := range edges {
			if e.Type == "requires" && e.ToNodeID == found.NodeID {
				if n, ok := byID[e.FromNodeID]; ok {
					deps = append(deps, n)
				}
			}
		}
	}
	held := byID[found.NodeID]
	if env.json {
		out := map[string]any{"item": found.ID, "action": resp.Data.Action, "node": held.Key, "status": held.Status, "dependents": depSummary(deps)}
		if !rs.empty() {
			out["raised"] = rs.String()
		}
		if err := renderJSON(env.out, out); err != nil {
			return reportError(env.errOut, err)
		}
		return exitOK
	}
	if found.NodeID == "" {
		// A graph_over_budget item belongs to the graph, not to a node.
		fmt.Fprintf(env.out, "%s %s on the graph\n", clean(found.Kind), action)
	} else {
		fmt.Fprintf(env.out, "%s %s on %s: node status %s\n", clean(found.Kind), action, clean(held.Key), clean(orUnknown(held.Status)))
	}
	if !rs.empty() {
		line := "raised: " + rs.String()
		if was := capSummary(*found); was != "" {
			line += " (it was: " + clean(was) + ")"
		}
		fmt.Fprintln(env.out, line)
	}
	if found.NodeID == "" {
		return exitOK
	}
	fmt.Fprintf(env.out, "dependents: %d\n", len(deps))
	for _, d := range deps {
		fmt.Fprintf(env.out, "  %s  %s  %s\n", clean(d.Key), clean(orUnknown(d.Status)), clean(d.WorkState))
	}
	return exitOK
}

func depSummary(deps []apiNodeFull) []map[string]string {
	out := make([]map[string]string, 0, len(deps))
	for _, d := range deps {
		out = append(out, map[string]string{"key": d.Key, "status": d.Status, "work_state": d.WorkState})
	}
	return out
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// kindActions is what each review kind accepts, for a row that does not list
// its own actions (the hosted queue's rows never do). It is the hosted
// service's whole validity table (enforcer-graph internal/review/review.go
// actionsByKind) plus Graph Watch Lite's own graph_over_budget. Some kinds
// take only part of their row at a given moment (verdict_unverified takes
// approve or reject while its run holds the node, accept when it does not);
// the server decides, and answers 400 invalid_action for a wrong word.
// kinds_test.go checks this table against the shared spec in testdata/dagspec.
var kindActions = map[string][]string{
	"observation_review":       {"keep", "merge", "discard"},
	"contradiction":            {"keep_a", "keep_b", "keep_both"},
	"verdict_rejected":         {"accept", "rejudge", "approve", "reject"},
	"verdict_unverified":       {"accept", "rejudge", "approve", "reject"},
	"output_uncertain":         {"dismiss"},
	"verdict_pending":          {"approve", "reject"},
	"low_confidence_rejection": {"approve", "reject", "rejudge"},
	"route_undecided":          {"approve", "reject"},
	"rejections_exhausted":     {"retry", "approve"},
	"landing_blocked":          {"retry"},
	"a2a_input_required":       {"reply", "fail"},
	"node_over_cap":            {"continue", "split"},
	"graph_over_budget":        {"continue", "dismiss"}, // Graph Watch Lite only
}

// actionsForKind is the table's row for a kind, nil for one it does not know.
func actionsForKind(kind string) []string { return append([]string(nil), kindActions[kind]...) }

// actionsFor is what resolves this item, by one rule everywhere actions are
// picked, printed or checked:
//
//   - a row that lists actions (the field is there, whatever it holds) says
//     what resolves it as it stands, and that is all graphwatch offers: its
//     non-blank words, or an empty, non-nil list when it has none, meaning
//     "nothing resolves this now". Never the kind's table: the service would
//     refuse the table's verbs;
//   - a row with no actions field (an older server, the hosted queue before it
//     lists them) gets its kind's row of the table, else nothing (nil): an
//     item of an unknown kind is never filled with a guess and is answered in
//     the app.
//
// The difference between the two empties is nil against non-nil, kept by the
// decoder (apiReviewItem.Actions), here, and in inboxEntry.Actions.
func actionsFor(it apiReviewItem) []string {
	if !it.listsActions() {
		return actionsForKind(it.Kind)
	}
	own := []string{}
	for _, a := range it.Actions {
		if strings.TrimSpace(a) != "" {
			own = append(own, a)
		}
	}
	return own
}

// nothingResolves is true for an item whose row lists no action: the service
// says nothing resolves it as it stands. It is not an unknown kind (nil
// actions), which graphwatch simply cannot answer.
func (it apiReviewItem) nothingResolves() bool {
	return it.listsActions() && len(actionsFor(it)) == 0
}

// nothingResolves is the same fact on an inbox entry (a review row only).
func (e inboxEntry) nothingResolves() bool {
	return e.Type == "review" && e.Actions != nil && len(e.Actions) == 0
}

// nothingNote is what a row that lists no action says where its actions would
// be. Unlike inAppNote it does not suggest updating graphwatch: waiting is the
// answer until the row lists something.
const nothingNote = "nothing resolves this one as it stands now: look at it in the app"

// MarshalJSON keeps an empty actions list on a review row: omitempty would
// drop it, and "nothing resolves this" must not read as an unknown kind (no
// field). A review row with no list (nil) still omits the field.
func (e inboxEntry) MarshalJSON() ([]byte, error) {
	type plain inboxEntry // without the method, so it does not call itself
	out := struct {
		plain
		Actions *[]string `json:"actions,omitempty"` // shadows plain's
	}{plain: plain(e)}
	if e.Actions != nil {
		out.Actions = &e.Actions
	}
	return json.Marshal(out)
}

// listRefusal is the sentence that stops a resolve before anything is sent, or
// "" when the row lets the word through. A row with no actions field lets
// every word through (the service decides, as it always has). A row that lists
// actions is the service's own answer to "what resolves this now": an empty
// one is refused whatever the word, another is refused for a word it does not
// list. The one exception is merge with --into, which the service takes on an
// observation_review item whose row leaves merge out (its list leaves merge
// out until the suspected original is a live observation; an explicit target
// does not need one).
func listRefusal(graph string, it apiReviewItem, action string, hasInto bool) string {
	if !it.listsActions() {
		return ""
	}
	own := actionsFor(it)
	switch {
	case len(own) == 0:
		return fmt.Sprintf("nothing resolves %s (%s) as it stands now: its row lists no action.\n  Look at it in the app; graphwatch inbox %s lists it with actions once something does.",
			clean(it.ID), clean(it.Kind), clean(graph))
	case slices.Contains(own, action), action == "merge" && hasInto:
		return ""
	}
	return fmt.Sprintf("%s does not resolve %s (%s) as it stands now: its row lists %s.", clean(action), clean(it.ID), clean(it.Kind), clean(strings.Join(own, "|")))
}
