package main

import (
	"context"
	"encoding/json"
	"net/url"
	"time"
)

// apiReviewItem is one human review item (GET /graphs/{id}/review). Kind and
// State are kept verbatim: the service owns their vocabulary.
type apiReviewItem struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	NodeID    string         `json:"node_id"`
	NodeKey   string         `json:"node_key"`
	Verdict   *apiVerdictRef `json:"verdict"`
	RunID     string         `json:"run_id"`
	State     string         `json:"state"`
	Reason    string         `json:"reason"`
	CreatedAt time.Time      `json:"created_at"`
	// Title and Actions say the question in plain words and the actions that
	// resolve the item as it stands now. Graph Watch Lite sends them, and so
	// does the hosted queue once it is deployed. A field that is there and
	// empty (a non-nil, empty list) means nothing resolves the item now; a
	// field that is not there (nil: an older server, or null) means "use the
	// table for the kind" (actionsFor). Decode only into this field and keep
	// the difference: do not copy it through append or a conversion.
	Title   string   `json:"title"`
	Actions []string `json:"actions"`
	// OverCap is set on a node_over_cap item; its reason is the detail a
	// hosted row, which has no reason of its own, is shown with, and its caps
	// and usage are what a person sees before raising the cap. OverBudget is
	// Graph Watch Lite's, on a graph_over_budget item.
	OverCap    *apiOverCap     `json:"over_cap"`
	OverBudget *apiOverBudget  `json:"over_budget"`
	Raw        json.RawMessage `json:"-"`
}

// listsActions is true when the row carries an actions list at all, even an
// empty one: the service has said what resolves the item, and a table must
// not answer for it.
func (it apiReviewItem) listsActions() bool { return it.Actions != nil }

// open is the one test for an open review item, used by every view: the
// inbox, attend, the watch view's panel and header, and the inspector.
func (it apiReviewItem) open() bool { return isOpenReview(it.State) }

// apiVerdictRef is the part of an item's verdict the inbox shows: the
// criteria with the judge's probability for each, and the vote tally when the
// run is in validation.
type apiVerdictRef struct {
	Criteria []struct {
		Text string  `json:"text"`
		Noul float64 `json:"noul"`
	} `json:"criteria"`
	Validation *struct {
		Tally *struct {
			Accept    int `json:"accept"`
			Reject    int `json:"reject"`
			Undecided int `json:"undecided"`
		} `json:"tally"`
	} `json:"validation"`
}

// resolveRequest is the body of POST /graphs/{id}/review/{item}/resolve.
type resolveRequest struct {
	Action string `json:"action"`
	Note   string `json:"note,omitempty"`
	// Into is the observation a merge folds into; Text answers an a2a
	// input_required item; ProfileID routes an undecided node.
	Into      string `json:"into,omitempty"`
	Text      string `json:"text,omitempty"`
	ProfileID string `json:"profile_id,omitempty"`
	// MaxTurns and MaxUSD are the raised cap a continue on a node_over_cap
	// item needs (one at least); TokenBudget is the raised budget a continue
	// on a graph_over_budget item needs (Graph Watch Lite's own).
	MaxTurns    *int64   `json:"max_turns,omitempty"`
	MaxUSD      *float64 `json:"max_usd,omitempty"`
	TokenBudget *int64   `json:"token_budget,omitempty"`
}

// resolveResponse is the service's record of the resolution.
type resolveResponse struct {
	Data struct {
		Action     string `json:"action"`
		ItemID     string `json:"item_id"`
		Kind       string `json:"kind"`
		ResolvedBy string `json:"resolved_by"`
	} `json:"data"`
}

// resolveReview is a write. It is not retried: a second resolve of the same
// item answers already_resolved.
func (c *client) resolveReview(ctx context.Context, graphID, itemID string, req resolveRequest) (resolveResponse, error) {
	var out resolveResponse
	err := c.do(ctx, "POST", "/graphs/"+url.PathEscape(graphID)+"/review/"+url.PathEscape(itemID)+"/resolve", req, &out)
	return out, err
}

// reviewItems reads the queue (GET only).
func (c *client) reviewItems(ctx context.Context, graphID string) ([]apiReviewItem, error) {
	raw, err := page[json.RawMessage](ctx, c, "/graphs/"+graphID+"/review")
	if err != nil {
		return nil, err
	}
	items := make([]apiReviewItem, 0, len(raw))
	for _, r := range raw {
		var it apiReviewItem
		if err := json.Unmarshal(r, &it); err != nil {
			return nil, err
		}
		it.Raw = r
		items = append(items, it)
	}
	return items, nil
}
