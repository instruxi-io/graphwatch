package main

import (
	"encoding/json"
	"fmt"
)

// Paging. The hosted service pages most lists by limit and offset, and some
// (the review queue) by an opaque next_cursor only, ignoring offset; Graph
// Watch Lite takes both. A client that sent offset to a cursor-only list read
// page one again for every offset, and one that stopped only on a short page
// never stopped. Every paging loop therefore runs through a pageGuard: it
// fails when a page starts with the row the previous page started with (the
// server ignored where we asked to start) or when the server hands back the
// cursor it just took, and after maxListPages pages whatever the server says.

// maxListPages bounds one list read: 200,000 rows at 200 a page.
const maxListPages = 1000

// pagingError is a list the server would not let us page through.
type pagingError struct {
	path, why string
	repeat    bool // a page started where the previous one did
}

func (e *pagingError) Error() string {
	return "reading " + e.path + ": " + e.why + "; stopped reading"
}

type pageGuard struct {
	path   string
	pages  int
	first  string // the previous page's first row, "" when it had none
	cursor string // the cursor the previous page gave, sent with this request
}

// check is called once per page with the key of its first row ("" for an
// empty page) and the next cursor it gave ("" in offset mode).
func (g *pageGuard) check(first, cursor string) error {
	g.pages++
	if g.pages > maxListPages {
		return &pagingError{path: g.path, why: fmt.Sprintf("still more after %d pages", maxListPages)}
	}
	if first != "" && first == g.first {
		return &pagingError{path: g.path, why: "the server answered the same page twice (it ignored the offset or cursor)", repeat: true}
	}
	if cursor != "" && cursor == g.cursor {
		return &pagingError{path: g.path, why: "the server gave back the cursor it was sent"}
	}
	g.first, g.cursor = first, cursor
	return nil
}

// rowKey names a row for the guard: its "id" when it has one, else the
// whole row as JSON.
func rowKey(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	var m struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(b, &m) == nil && len(m.ID) > 0 && string(m.ID) != "null" {
		return string(m.ID)
	}
	return string(b)
}

func firstKey[T any](rows []T) string {
	if len(rows) == 0 {
		return ""
	}
	return rowKey(rows[0])
}

// nextCursor reads a list envelope's next_cursor. present is false when the
// server sent no such field (it pages by offset); a null or empty cursor
// with present true is the last page.
func nextCursor(raw json.RawMessage) (cur string, present bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil {
		return "", true
	}
	return *s, true
}
