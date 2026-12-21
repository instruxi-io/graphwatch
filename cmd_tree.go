package main

import (
	"context"
	"flag"
	"fmt"
	"time"
)

func init() {
	register("tree", "a graph as a git-style tree: one node per line, rails for what waits on what (prints once; --layout tree watches)", runTree)
	commandFlags["tree"] = func(fs *flag.FlagSet) {
		fs.Int("cols", 0, "columns to draw (default: the terminal's width, or 120 when piped)")
	}
}

// runTree prints the tree layout once. Read-only: GETs only.
func runTree(ctx context.Context, env *cliEnv, args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(env.errOut, "usage: graphwatch tree [--cols <n>] <graph>")
		return exitUsage
	}
	if env.json {
		fmt.Fprintln(env.errOut, "graphwatch: tree is a drawing; for data use `graphwatch nodes --json` and `graphwatch edges --json`")
		return exitUsage
	}
	id, code := resolveGraph(ctx, env, args[0])
	if code != exitOK {
		return code
	}
	g, err := env.client.graph(ctx, id)
	if err != nil {
		return reportError(env.errOut, err)
	}
	ns, err := env.client.nodes(ctx, id)
	if err != nil {
		return reportError(env.errOut, err)
	}
	es, err := env.client.edges(ctx, id)
	if err != nil {
		return reportError(env.errOut, err)
	}
	v := newView()
	if g.DependencyEdgeType != "" {
		v.edgeT = g.DependencyEdgeType
	}
	v.apply(ns, es)
	v.setHeld(heldOnce(ctx, env.client, id))
	width := 0
	fmt.Sscan(env.fs.Lookup("cols").Value.String(), &width)
	if width <= 0 {
		width = 120
		if env.isTTY {
			width, _ = termSize()
		}
	}
	st, err := env.client.stats(ctx, id)
	if err != nil { // the rails are still worth printing without the figures
		fmt.Fprintln(env.errOut, "graphwatch: run time and tokens not loaded:", reportMsg(err))
	}
	for _, line := range wfLines(v.treeRows(st, g.Slug, width, time.Now()), env.useColor()) {
		fmt.Fprintln(env.out, line)
	}
	return exitOK
}
