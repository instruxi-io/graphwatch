package main

import (
	"fmt"
	"reflect"
	"testing"
)

// reachedPlan is a finished chain, an open step after it, and finished steps
// after the open one that also need the chain.
func reachedPlan() map[string]*gnode {
	nodes := map[string]*gnode{}
	add := func(id, status string, pre ...string) {
		nodes[id] = &gnode{id: id, key: id, status: status, prereqs: pre}
		for _, p := range pre {
			nodes[p].children = append(nodes[p].children, id)
		}
	}
	add("d1", "done")
	for i := 2; i <= 9; i++ {
		add(fmt.Sprint("d", i), "done", fmt.Sprint("d", i-1))
	}
	add("u", "active", "d9")
	add("c", "cancelled", "u", "d8")
	add("w", "active", "c")
	return nodes
}

// acyclic fails when some step is, through the drawn edges, its own
// prerequisite.
func acyclic(t *testing.T, nodes map[string]*gnode) {
	t.Helper()
	state := map[string]int{}
	var walk func(string)
	walk = func(id string) {
		switch state[id] {
		case 1:
			t.Fatalf("cycle through %s", id)
		case 0:
			state[id] = 1
			for _, p := range nodes[id].prereqs {
				walk(p)
			}
			state[id] = 2
		}
	}
	for id := range nodes {
		walk(id)
	}
}

func TestCondenseNeverMakesACycle(t *testing.T) {
	cd := condense(reachedPlan(), defaultCondense, nil)
	acyclic(t, cd.nodes)
	// d1..d9 fold; c is finished but behind an open step, so it stays itself.
	if g := cd.nodes["group:d1"]; g == nil || g.members != 9 || cd.nodes["c"] == nil {
		t.Errorf("drawn %v", cd.groupOf)
	}
}

func TestLayersOfACycleAreTheSameEveryTime(t *testing.T) {
	nodes := map[string]*gnode{}
	for i := range 6 {
		id := fmt.Sprint("n", i)
		nodes[id] = &gnode{id: id, prereqs: []string{fmt.Sprint("n", (i+1)%6)}}
	}
	first := layers(nodes)
	for range 200 {
		if got := layers(nodes); !reflect.DeepEqual(got, first) {
			t.Fatalf("%v then %v", first, got)
		}
	}
}

func TestCurrentEpochIsTheLastMarkedCurrent(t *testing.T) {
	es := []apiEpoch{{Epoch: 1, Current: true}, {Epoch: 2, Current: true}, {Epoch: 3}}
	if got := currentEpoch(es); got != 2 {
		t.Errorf("current epoch %d, want 2", got)
	}
}
