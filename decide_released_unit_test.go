package main

import (
	"strings"
	"testing"
)

// The difference the decision printed, on its own.
func TestReleasedByIsTheDifference(t *testing.T) {
	before := []apiNodeFull{{ID: "a", Key: "a"}, {ID: "b", Key: "b"}}
	after := []apiFrontierNode{{NodeID: "b", Key: "b"}, {NodeID: "c", Key: "c"}, {Key: "a"}, {Key: "d"}, {}}
	got := releasedBy(before, after)
	var keys []string
	for _, n := range got {
		keys = append(keys, n.NodeID+"/"+n.Key)
	}
	// c is new; the id-less a was there; d is new; an entry that says nothing
	// about itself cannot be shown to have been there.
	if strings.Join(keys, " ") != "c/c /d /" {
		t.Errorf("released %v", keys)
	}
	if got := releasedBy(nil, nil); len(got) != 0 {
		t.Errorf("%v", got)
	}
}
