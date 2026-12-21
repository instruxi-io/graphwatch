package main

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Ids in a table must be usable: a person copies one into resolve or decide.
// Graph Watch Lite makes ids in time order, so the first 8 characters are the
// same for everything made in the same minute, and its review item ids start
// with the item's kind (node_over_cap:<run id>), which the kind column already
// says. A table therefore shows the shortest prefix that is unique among the
// rows it shows (never fewer than minIDLen characters), after dropping the
// kind when the kind has its own column.

// minIDLen is the fewest characters of an id a table shows.
const minIDLen = 8

// minMatchLen is the fewest characters of an id a command takes as a prefix.
const minMatchLen = 4

// withoutKind is a review item's id without the kind it starts with (Lite's
// <kind>:<id>); an id that does not start with its kind is returned as is.
func withoutKind(id, kind string) string {
	if kind == "" {
		return id
	}
	return strings.TrimPrefix(id, kind+":")
}

// idRow is one row of a table with an id column; kind is the row's own kind
// when a kind column shows it, "" when the id has no kind to drop.
type idRow struct{ id, kind string }

// tableIDs is the id column for rows: each id without its kind, then the
// shortest prefix no other id in the column shares. Two different ids that
// are the same without their kinds keep their kinds, so no two rows with
// different ids ever read the same.
func tableIDs(rows []idRow) []string {
	shown := make([]string, len(rows))
	first := map[string]string{} // id without its kind -> the id it came from
	clash := map[string]bool{}
	for i, r := range rows {
		shown[i] = withoutKind(r.id, r.kind)
		if o, ok := first[shown[i]]; ok && o != r.id {
			clash[shown[i]] = true
		} else if !ok {
			first[shown[i]] = r.id
		}
	}
	for i, r := range rows {
		if clash[shown[i]] {
			shown[i] = r.id
		}
	}
	return shortestPrefixes(shown, minIDLen)
}

// shortestPrefixes returns, for each id, its shortest prefix of at least min
// characters that is not also a prefix of a different id in ids. The same id
// twice (two review items on one node share a node id) reads the same twice.
// An id that is itself a prefix of another is returned whole.
func shortestPrefixes(ids []string, min int) []string {
	distinct := append([]string(nil), ids...)
	sort.Strings(distinct)
	distinct = slices.Compact(distinct)
	// Sorted, the ids that share the longest prefix with one are its neighbours.
	need := make(map[string]int, len(distinct))
	for i, id := range distinct {
		n := 0
		if i > 0 {
			n = max(n, commonPrefix(id, distinct[i-1]))
		}
		if i+1 < len(distinct) {
			n = max(n, commonPrefix(id, distinct[i+1]))
		}
		need[id] = n + 1
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		n := max(need[id], min)
		for n < len(id) && !utf8.RuneStart(id[n]) {
			n++
		}
		if n >= len(id) {
			out[i] = id
			continue
		}
		out[i] = id[:n]
	}
	return out
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// reviewMatches are the items want names. An exact id is that item alone.
// Otherwise it is every item whose id, or whose id without its kind, starts
// with want (at least minMatchLen characters, which is what a table shows and
// more). A prefix that fits an open item and a resolved one names the open
// one: the tables list only open items, and a resolved item cannot be
// answered again.
func reviewMatches(items []apiReviewItem, want string) []apiReviewItem {
	for _, it := range items {
		if it.ID == want {
			return []apiReviewItem{it}
		}
	}
	if len(want) < minMatchLen {
		return nil
	}
	var all, open []apiReviewItem
	for _, it := range items {
		if strings.HasPrefix(it.ID, want) || strings.HasPrefix(withoutKind(it.ID, it.Kind), want) {
			all = append(all, it)
			if it.open() {
				open = append(open, it)
			}
		}
	}
	if len(open) > 0 {
		return open
	}
	return all
}

// pickReviewItem finds the one item want names, or prints why not (exit 2 for
// an ambiguous prefix, with every candidate whole so one can be pasted, exit 1
// for none) and returns a code.
func pickReviewItem(errOut io.Writer, items []apiReviewItem, graphID, want string) (*apiReviewItem, int) {
	m := reviewMatches(items, want)
	switch len(m) {
	case 0:
		fmt.Fprintf(errOut, "graphwatch: no review item %q in graph %s\n", want, graphID)
		return nil, exitRuntime
	case 1:
		return &m[0], exitOK
	}
	fmt.Fprintf(errOut, "graphwatch: item prefix %q is ambiguous; it fits %d items:\n", want, len(m))
	for _, it := range m {
		fmt.Fprintf(errOut, "  %s  %s  %s\n", clean(it.ID), clean(it.Kind), clean(it.NodeKey))
	}
	return nil, exitUsage
}
