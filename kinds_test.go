package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// testdata/dagspec is a copy of enforcer-dag's spec/statuses.json, the shared
// word lists both servers answer with (scripts/sync-dagspec.sh). It is changed
// there, not here: the copy must still match the digest the script wrote.
func TestDagspecCopyIsUnchanged(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "dagspec", "statuses.json"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "dagspec", "DIGEST"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != strings.TrimSpace(string(want)) {
		t.Fatalf("testdata/dagspec/statuses.json was edited by hand or copied without the script: digest %s, DIGEST says %s.\n"+
			"Change it in enforcer-dag and run scripts/sync-dagspec.sh <checkout>.", got, strings.TrimSpace(string(want)))
	}
}

// specValue is one value of a set in statuses.json. A review_kind entry also
// lists the actions the kind takes.
type specValue struct {
	Value   string   `json:"value"`
	Profile string   `json:"profile"`
	Actions []string `json:"actions"`
}

func readSpecSets(t *testing.T) map[string][]specValue {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "dagspec", "statuses.json"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Sets map[string]json.RawMessage `json:"sets"`
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	out := map[string][]specValue{}
	for name, raw := range spec.Sets {
		var vs []specValue
		if json.Unmarshal(raw, &vs) == nil {
			out[name] = vs
		}
	}
	return out
}

// awaitingSpec are actions both servers take that the copied spec does not
// list yet (enforcer-dag's review_action lacks them; finding F28 of the
// 2026-12-21 plan). The test fails once the spec has them, so this list is
// emptied in the same change that syncs the new spec.
var awaitingSpec = []string{"continue", "split"}

// liteOnlyKinds are review kinds only Graph Watch Lite raises. The shared
// spec may leave them out.
var liteOnlyKinds = []string{"graph_over_budget"}

// The kind table graphwatch falls back to (for rows that list no actions)
// says no more than the shared spec: every action in it is a review_action,
// and once the spec carries review_kind, every kind and its actions match it.
func TestKindTableMatchesSpec(t *testing.T) {
	sets := readSpecSets(t)
	known := map[string]bool{}
	for _, v := range sets["review_action"] {
		known[v.Value] = true
	}
	if len(known) == 0 {
		t.Fatal("the spec copy has no review_action set")
	}
	for _, a := range awaitingSpec {
		if known[a] {
			t.Errorf("the spec now lists %q: remove it from awaitingSpec", a)
		}
	}
	for kind, acts := range kindActions {
		for _, a := range acts {
			if !known[a] && !slices.Contains(awaitingSpec, a) {
				t.Errorf("%s takes %q, which is not a review_action in the spec", kind, a)
			}
		}
	}
	kinds, ok := sets["review_kind"]
	if !ok {
		t.Logf("the spec copy has no review_kind set yet; checked actions only")
		return
	}
	inSpec := map[string]bool{}
	for _, k := range kinds {
		inSpec[k.Value] = true
		got := kindActions[k.Value]
		if got == nil {
			t.Errorf("the spec lists kind %s (%s); kindActions does not", k.Value, strings.Join(k.Actions, ", "))
			continue
		}
		a, b := slices.Clone(got), slices.Clone(k.Actions)
		sort.Strings(a)
		sort.Strings(b)
		if !slices.Equal(a, b) {
			t.Errorf("%s: kindActions has %v, the spec %v", k.Value, got, k.Actions)
		}
	}
	for kind := range kindActions {
		if !inSpec[kind] && !slices.Contains(liteOnlyKinds, kind) {
			t.Errorf("kindActions has %s, which the spec does not list", kind)
		}
	}
}

// The table is complete: every kind the hosted service raises (its
// actionsByKind, 12 kinds) and Graph Watch Lite's graph_over_budget.
func TestKindTableIsComplete(t *testing.T) {
	want := []string{"a2a_input_required", "contradiction", "graph_over_budget", "landing_blocked", "low_confidence_rejection",
		"node_over_cap", "observation_review", "output_uncertain", "rejections_exhausted", "route_undecided",
		"verdict_pending", "verdict_rejected", "verdict_unverified"}
	var got []string
	for k := range kindActions {
		got = append(got, k)
	}
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Fatalf("kinds %v\nwant  %v", got, want)
	}
}
