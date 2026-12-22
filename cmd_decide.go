package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

func init() {
	register("decide", "record an arbitrator's decision on a gate node (a write): decide <graph> <node key|id> <decision> [--note text] [--follow-up key]...", runDecide)
	commandFlags["decide"] = func(fs *flag.FlagSet) {
		fs.String("note", "", "context for the decision, at most 4000 characters")
		fs.Var(new(repeated), "follow-up", "node key to work next, recorded with the decision; repeat for several")
	}
}

const decideUsage = "usage: graphwatch decide <graph> <node key|id> <decision> [--note text] [--follow-up key]..."

// repeated is a string flag that may be given more than once.
type repeated []string

func (r *repeated) String() string     { return strings.Join(*r, ",") }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

func runDecide(ctx context.Context, env *cliEnv, args []string) int {
	fs := flag.NewFlagSet("decide", flag.ContinueOnError)
	fs.SetOutput(env.errOut)
	note := fs.String("note", "", "")
	var follow repeated
	fs.Var(&follow, "follow-up", "")
	// Flags may follow the positional arguments, and the shared set may already
	// have parsed some that preceded them.
	if f := env.fs.Lookup("note"); f != nil {
		*note = f.Value.String()
	}
	if f := env.fs.Lookup("follow-up"); f != nil {
		if v, ok := f.Value.(*repeated); ok {
			follow = append(follow, *v...)
		}
	}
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
	if len(pos) != 3 {
		fmt.Fprintln(env.errOut, decideUsage)
		return exitUsage
	}
	graphID, ref, decision := pos[0], pos[1], pos[2]

	nodes, err := env.client.nodesFull(ctx, graphID)
	if err != nil {
		return reportError(env.errOut, err)
	}
	node := findNode(nodes, ref)
	if node == nil {
		// The id inbox shows is the shortest prefix unique among its rows, so
		// a gate is also found by the start of its id. Gates made in the same
		// minute share their first characters, and the inbox lists only the
		// gates that need a decision: when the start fits several, the ones
		// that need one are the ones meant.
		m := gatesByPrefix(nodes, ref)
		if len(m) > 1 {
			m = gatesToDecide(ctx, env.client, graphID, m)
		}
		switch len(m) {
		case 0:
			fmt.Fprintf(env.errOut, "graphwatch: no node %q in graph %s\n", ref, graphID)
			return exitRuntime
		case 1:
			node = &m[0]
		default:
			fmt.Fprintf(env.errOut, "graphwatch: gate prefix %q is ambiguous; it fits %d gates:\n", ref, len(m))
			for _, g := range m {
				fmt.Fprintf(env.errOut, "  %s  %s\n", clean(g.ID), clean(g.Key))
			}
			return exitUsage
		}
	}
	// What can be claimed before the decision, to tell what the decision
	// released from what was ready already. One read of what the viewer
	// already reads; --json prints the server's answer as it came and needs
	// none. A read that fails leaves the answer's list under its own label.
	var before []apiNodeFull
	beforeKnown := false
	if !env.json {
		if fr, ferr := env.client.frontier(ctx, graphID); ferr == nil {
			before, beforeKnown = fr.Data, true
		}
	}
	resp, err := env.client.decideGate(ctx, graphID, node.ID, decideRequest{Decision: decision, Note: *note, FollowUps: follow})
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			switch {
			case ae.status == 403:
				fmt.Fprintln(env.errOut, "you are not an arbitrator on this graph")
				return exitRuntime
			case ae.status == 409 && ae.code == "not_a_gate":
				fmt.Fprintf(env.errOut, "%s is not a gate\n", node.Key)
				return exitRuntime
			}
		}
		return reportError(env.errOut, err)
	}
	status := "unknown"
	if after, err := env.client.nodesFull(ctx, graphID); err == nil {
		if n := findNode(after, node.ID); n != nil {
			status = n.Status
		}
	}
	if env.json {
		if err := renderJSON(env.out, map[string]any{"node": node.Key, "status": status, "frontier": resp.Frontier}); err != nil {
			return reportError(env.errOut, err)
		}
		return exitOK
	}
	fmt.Fprintf(env.out, "%s decided %q: status %s\n", clean(node.Key), decision, clean(status))
	printReleased(env.out, resp.Frontier, before, beforeKnown)
	return exitOK
}

// printReleased says what a decision made claimable. The server's answer is
// the frontier after it: every step that can be claimed now, including those
// that were ready before and have nothing to do with the decision. With the
// frontier as it was before, the difference is what the decision released;
// without it (the read failed, or the graph has no frontier) the whole list
// is printed under a label that claims no more than it knows.
func printReleased(w io.Writer, after []apiFrontierNode, before []apiNodeFull, beforeKnown bool) {
	if !beforeKnown {
		if len(after) == 0 {
			fmt.Fprintln(w, "nothing is ready to claim now")
			return
		}
		fmt.Fprintf(w, "ready to claim now (%d):\n", len(after))
		printFrontierNodes(w, after)
		return
	}
	released := releasedBy(before, after)
	if len(released) == 0 {
		fmt.Fprintln(w, "nothing new is ready to claim")
		return
	}
	fmt.Fprintf(w, "released %d:\n", len(released))
	printFrontierNodes(w, released)
}

func printFrontierNodes(w io.Writer, nodes []apiFrontierNode) {
	for _, f := range nodes {
		fmt.Fprintf(w, "  %s  %s\n", clean(f.Key), clean(f.Title))
	}
}

// releasedBy is the nodes of after that were not on the frontier before,
// matched by node id (by key when the answer carries no id).
func releasedBy(before []apiNodeFull, after []apiFrontierNode) []apiFrontierNode {
	ids, keys := map[string]bool{}, map[string]bool{}
	for _, n := range before {
		ids[n.ID] = true
		keys[n.Key] = true
	}
	var out []apiFrontierNode
	for _, f := range after {
		if (f.NodeID != "" && ids[f.NodeID]) || (f.NodeID == "" && f.Key != "" && keys[f.Key]) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// gatesByPrefix are the gates whose id starts with ref (at least minMatchLen
// characters).
func gatesByPrefix(nodes []apiNodeFull, ref string) []apiNodeFull {
	if len(ref) < minMatchLen {
		return nil
	}
	var out []apiNodeFull
	for _, n := range nodes {
		if n.Type == "gate" && strings.HasPrefix(n.ID, ref) {
			out = append(out, n)
		}
	}
	return out
}

// gatesToDecide narrows gates that share a prefix to the ones in the needs-you
// list (collectInbox: a gate ready to decide, or held by its decision and
// decided again), the way reviewMatches names an open item before a resolved
// one. When none of them needs a decision, or the list cannot be read, they
// are all returned and the caller says the prefix is ambiguous.
func gatesToDecide(ctx context.Context, c *client, graphID string, gates []apiNodeFull) []apiNodeFull {
	read, err := collectInbox(ctx, c, graphID)
	if err != nil {
		return gates
	}
	need := map[string]bool{}
	for _, e := range read.Entries {
		if e.Type == "gate" {
			need[e.ID] = true
		}
	}
	var out []apiNodeFull
	for _, g := range gates {
		if need[g.ID] {
			out = append(out, g)
		}
	}
	if len(out) == 0 {
		return gates
	}
	return out
}

// findNode matches a key or an id exactly.
func findNode(nodes []apiNodeFull, ref string) *apiNodeFull {
	for i := range nodes {
		if nodes[i].ID == ref || nodes[i].Key == ref {
			return &nodes[i]
		}
	}
	return nil
}
