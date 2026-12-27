package main

import "encoding/json"

// Branch rules: a gate's data.branches names, per decision, the steps that
// run; the others are cancelled when the gate is decided. A server without
// them sends none of this, so all of it is optional.

// decideBranch is the branch object of a decide answer. Chosen and Closed are
// node keys; Left are steps that should have closed and were not.
type decideBranch struct {
	Rule   int      `json:"rule"`
	Chosen []string `json:"chosen"`
	Closed []string `json:"closed"`
	Left   []struct {
		Key    string `json:"key"`
		Status string `json:"status"`
	} `json:"left"`
}

// closedBy names the gate decision that closed a step.
type closedBy struct {
	Gate     string `json:"gate"`
	Decision string `json:"decision"`
}

// decodeBranch reads the answer's branch object. An answer with none, or one
// of a shape this build does not know, gives nil: the decision is recorded by
// then and must still be reported.
func decodeBranch(raw json.RawMessage) *decideBranch {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var b decideBranch
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	return &b
}
