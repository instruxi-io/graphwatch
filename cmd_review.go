package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
)

func init() {
	register("review", "list the human review items on a graph (most hold nothing): review <graph> [--open|--all] | review show <graph> <item>", runReview)
}

const reviewUsage = "usage: graphwatch review <graph> [--open|--all]\n       graphwatch review show <graph> <item>"

// isOpenReview: anything not plainly finished counts as open, so a state the
// viewer has not heard of is shown rather than hidden.
func isOpenReview(state string) bool {
	switch strings.ToLower(state) {
	case "resolved", "closed", "dismissed", "done":
		return false
	}
	return true
}

func age(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func init() {
	// Declared on the shared set so `help review` lists them; runReview parses
	// them again because they may follow the graph argument.
	commandFlags["review"] = func(fs *flag.FlagSet) {
		fs.Bool("open", false, "only open items (the default)")
		fs.Bool("all", false, "open and resolved items")
	}
}

func runReview(ctx context.Context, env *cliEnv, args []string) int {
	if len(args) > 0 && args[0] == "show" {
		return runReviewShow(ctx, env, args[1:])
	}
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(env.errOut)
	open := fs.Bool("open", false, "only open items (the default)")
	all := fs.Bool("all", false, "open and resolved items")
	// Flags may follow the graph argument.
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	*open, *all = *open || flagSet(env, "open"), *all || flagSet(env, "all")
	if len(pos) != 1 || (*open && *all) {
		fmt.Fprintln(env.errOut, reviewUsage)
		return exitUsage
	}
	items, err := env.client.reviewItems(ctx, pos[0])
	if err != nil {
		return reportError(env.errOut, err)
	}
	var shown []apiReviewItem
	for _, it := range items {
		if *all || it.open() {
			shown = append(shown, it)
		}
	}
	// --limit cuts the rows, not the ids: an id reads as the shortest prefix
	// unique among everything listed, so it never fits an item that was cut
	// from the table (resolve and review show look at every open item).
	listed := shown
	if env.limit > 0 && len(shown) > env.limit {
		shown = shown[:env.limit]
	}
	if env.json {
		raws := make([]json.RawMessage, len(shown))
		for i, it := range shown {
			raws[i] = it.Raw
		}
		if err := renderJSON(env.out, raws); err != nil {
			return reportError(env.errOut, err)
		}
		return exitOK
	}
	// Each id column reads as the shortest prefix unique among its rows (ids.go;
	// the item column among every row listed, cut or not); the item's own
	// column has the kind in its next column, so drops it.
	var itemIDs, nodeIDs, runIDs []string
	idRows := make([]idRow, len(listed))
	for i, it := range listed {
		idRows[i] = idRow{id: it.ID, kind: it.Kind}
	}
	for _, it := range shown {
		nodeIDs, runIDs = append(nodeIDs, it.NodeID), append(runIDs, it.RunID)
	}
	itemIDs, nodeIDs, runIDs = tableIDs(idRows), shortestPrefixes(nodeIDs, minIDLen), shortestPrefixes(runIDs, minIDLen)
	rows := make([][]string, len(shown))
	for i, it := range shown {
		rows[i] = []string{clean(itemIDs[i]), clean(it.Kind), clean(nodeIDs[i]), clean(runIDs[i]), clean(it.State), age(it.CreatedAt), clean(it.Reason)}
	}
	env.table([]string{"ITEM", "KIND", "NODE", "RUN", "STATE", "AGE", "REASON"}, rows)
	return printGatesAwaiting(ctx, env, pos[0])
}

// gatesAwaitingDecision works out the gate nodes a person can decide now, for
// a server that does not say (no frontier held list): status active, failed or
// needs_review, with every prerequisite done or cancelled. A dependency edge (edgeType, the
// graph's dependency_edge_type) points from the dependent to its prerequisite,
// so a node's prerequisites are the To side of the edges that start at it.
func gatesAwaitingDecision(nodes []apiNodeFull, edges []apiEdge, edgeType string) []apiNodeFull {
	status := map[string]string{}
	for _, n := range nodes {
		status[n.ID] = n.Status
	}
	blocked := map[string]bool{}
	for _, e := range edges {
		if e.Type == edgeType && !finished(status[e.ToNodeID]) {
			blocked[e.FromNodeID] = true
		}
	}
	var out []apiNodeFull
	for _, n := range nodes {
		if n.Type != "gate" || blocked[n.ID] {
			continue
		}
		switch n.Status {
		case "active", "failed", "needs_review":
			out = append(out, n)
		}
	}
	return out
}

// gateOptions reads the decision options a gate declares in data.options.
func gateOptions(n apiNodeFull) []string {
	var d struct {
		Options []string `json:"options"`
	}
	if len(n.Data) == 0 || json.Unmarshal(n.Data, &d) != nil {
		return nil
	}
	return d.Options
}

// printGatesAwaiting adds the gate block under the item table: the gates in
// the needs-you list (collectInbox), so it agrees with inbox and the watch
// view. JSON output is left as the item list, so a script reading it sees no
// new shape.
func printGatesAwaiting(ctx context.Context, env *cliEnv, graphID string) int {
	if env.json {
		return exitOK
	}
	read, err := collectInbox(ctx, env.client, graphID)
	if err != nil {
		return reportError(env.errOut, err)
	}
	var rows [][]string
	for _, g := range read.Entries {
		if g.Type != "gate" {
			continue
		}
		opts := strings.Join(g.Options, " | ")
		if opts == "" {
			opts = "-"
		}
		state := "ready"
		if g.Why == "gate_held" {
			state = "held: decide again"
		}
		rows = append(rows, []string{clean(g.Node), clean(g.Title), state, clean(opts)})
	}
	if len(rows) > 0 {
		fmt.Fprintln(env.out, "\nGates awaiting a decision")
		env.table([]string{"KEY", "TITLE", "STATE", "OPTIONS"}, rows)
	}
	if read.Local {
		fmt.Fprintln(env.out, localNote(read))
	}
	return exitOK
}

func runReviewShow(ctx context.Context, env *cliEnv, args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(env.errOut, reviewUsage)
		return exitUsage
	}
	graphID, want := args[0], args[1]
	items, err := env.client.reviewItems(ctx, graphID)
	if err != nil {
		return reportError(env.errOut, err)
	}
	found, code := pickReviewItem(env.errOut, items, graphID, want)
	if found == nil {
		return code
	}
	nodes, err := env.client.nodes(ctx, graphID)
	if err != nil {
		return reportError(env.errOut, err)
	}
	edges, err := env.client.edges(ctx, graphID)
	if err != nil {
		return reportError(env.errOut, err)
	}
	keys := map[string]string{}
	for _, n := range nodes {
		keys[n.ID] = n.Key
	}
	// A requires edge points from the dependent to its prerequisite, so the
	// nodes that wait on the held node are the From side of edges ending at it.
	var deps []string
	for _, e := range edges {
		if e.Type == "requires" && e.ToNodeID == found.NodeID {
			deps = append(deps, e.FromNodeID)
		}
	}
	if env.json {
		out := map[string]any{"item": found.Raw, "dependents": deps}
		if err := renderJSON(env.out, out); err != nil {
			return reportError(env.errOut, err)
		}
		return exitOK
	}
	w := env.out
	fmt.Fprintf(w, "item:   %s\nkind:   %s\nstate:  %s\nage:    %s\n", found.ID, found.Kind, found.State, age(found.CreatedAt))
	fmt.Fprintf(w, "node:   %s\n", labelled(found.NodeID, keys))
	fmt.Fprintf(w, "run:    %s\n", found.RunID)
	fmt.Fprintf(w, "reason: %s\n", clean(found.Reason))
	if c := capSummary(*found); c != "" {
		fmt.Fprintf(w, "limit:  %s\n", clean(c))
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "dependents (unblocked when this item is resolved): %d\n", len(deps))
	printDependents(w, deps, keys)
	return exitOK
}

func labelled(id string, keys map[string]string) string {
	if k := keys[id]; k != "" {
		return clean(id) + " (" + clean(k) + ")"
	}
	return clean(id)
}

func printDependents(w io.Writer, deps []string, keys map[string]string) {
	for _, d := range deps {
		fmt.Fprintf(w, "  dependent: %s\n", labelled(d, keys))
	}
}
