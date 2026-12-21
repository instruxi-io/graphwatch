package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

// specAction is one action a review_kind takes. The spec writes it as an
// object, {"action": "retry", "when": "..."}; a bare string is accepted too,
// so a change in how the spec words it is read, not skipped.
type specAction string

func (a *specAction) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*a = specAction(s)
		return nil
	}
	var o struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	if o.Action == "" {
		return fmt.Errorf("an action with no name: %s", b)
	}
	*a = specAction(o.Action)
	return nil
}

// specValue is one value of a set in statuses.json. A review_kind entry also
// lists the actions the kind takes.
type specValue struct {
	Value   string       `json:"value"`
	Profile string       `json:"profile"`
	Actions []specAction `json:"actions"`
}

func (v specValue) actions() []string {
	out := make([]string, len(v.Actions))
	for i, a := range v.Actions {
		out[i] = string(a)
	}
	return out
}

// readSpecSet reads one named set of the copied spec. A set that is not there
// is not an error (ok is false); one that is there and cannot be read is: a
// check that skips what it cannot parse checks nothing.
func readSpecSet(t *testing.T, name string) (values []specValue, ok bool) {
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
	raw, ok := spec.Sets[name]
	if !ok {
		return nil, false
	}
	if err := json.Unmarshal(raw, &values); err != nil {
		t.Fatalf("the spec's %s set cannot be read: %v", name, err)
	}
	for _, v := range values {
		if v.Value == "" {
			t.Fatalf("the spec's %s set has an entry with no value", name)
		}
	}
	return values, true
}

// awaitingSpec are actions both servers take that the copied spec does not
// list yet. It is empty since the spec copy came from enforcer-dag at 012a20c,
// which lists continue and split (finding F28 of the 2026-12-21 plan). The test
// fails once the spec has an action named here, so the entry is removed in the
// same change that syncs the spec.
var awaitingSpec []string

// liteOnlyKinds are review kinds only Graph Watch Lite raises. The shared
// spec may leave them out.
var liteOnlyKinds = []string{"graph_over_budget"}

// The kind table graphwatch falls back to (for rows that list no actions)
// says no more than the shared spec: every action in it is a review_action,
// and once the spec carries review_kind, every kind and its actions match it.
func TestKindTableMatchesSpec(t *testing.T) {
	known := map[string]bool{}
	actions, _ := readSpecSet(t, "review_action")
	for _, v := range actions {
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
	kinds, ok := readSpecSet(t, "review_kind")
	if !ok {
		t.Logf("the spec copy has no review_kind set yet; checked actions only")
		return
	}
	inSpec := map[string]bool{}
	for _, k := range kinds {
		inSpec[k.Value] = true
		got := kindActions[k.Value]
		if got == nil {
			t.Errorf("the spec lists kind %s (%s); kindActions does not", k.Value, strings.Join(k.actions(), ", "))
			continue
		}
		a, b := slices.Clone(got), k.actions()
		sort.Strings(a)
		sort.Strings(b)
		if !slices.Equal(a, b) {
			t.Errorf("%s: kindActions has %v, the spec %v", k.Value, got, k.actions())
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

// The spec writes a kind's actions as objects; a bare string reads the same,
// and anything else is an error, never a set that is quietly dropped.
func TestSpecActionReadsBothForms(t *testing.T) {
	var v specValue
	if err := json.Unmarshal([]byte(`{"value":"k","actions":["retry",{"action":"approve","when":"x"}]}`), &v); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(v.actions(), ","); got != "retry,approve" {
		t.Errorf("actions %q", got)
	}
	for _, bad := range []string{`{"value":"k","actions":[{"when":"x"}]}`, `{"value":"k","actions":[7]}`} {
		if err := json.Unmarshal([]byte(bad), &v); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
}
