package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Stream reconnect pacing. A connection that ends sooner than streamSteady
// (a server that accepts and closes at once, or keeps refusing us with a
// closed frame) does not reset the back-off, so it is retried less and less
// often instead of about once a second for as long as the view is open.
// Variables so a test can run the pacing in milliseconds.
var (
	streamBackoffMin = time.Second
	streamBackoffMax = 15 * time.Second
	streamSteady     = 5 * time.Second
)

// closedFrame is what a stream's last frame says (contract §6): why the server
// ended it and what to do before reconnecting. Hosted sends access_revoked,
// credential_expired (action refresh_credential), shutting_down,
// recheck_failed and slow_consumer; Graph Watch Lite the same less
// credential_expired. retry: is the server's delay before reconnecting.
type closedFrame struct {
	Reason string `json:"reason"`
	Action string `json:"action"`
	retry  time.Duration
}

// streamFrom holds the SSE connection open from the cursor last ("" is live), reconnecting with Last-Event-ID so a
// blip loses nothing (contract §4). status reports "live" on the first frame of every connection, "reconnecting"
// while it waits to reconnect, and "refused…" when it gives up.
func (c *client) streamFrom(ctx context.Context, graphID, last string, fn func(sseEvent), status func(string)) {
	backoff := streamBackoffMin
	fresh := false     // send fresh headers on the next connect
	refreshed := false // the last connect already answered a 401 with fresh headers
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/graphs/"+graphID+"/stream", nil)
		if err := c.authorize(ctx, req, fresh || refreshed); err != nil {
			status("refused: " + err.Error())
			return
		}
		fresh = false
		req.Header.Set("Accept", "text/event-stream")
		if last != "" {
			req.Header.Set("Last-Event-ID", last)
		}
		began := time.Now()
		var wait time.Duration // the server's retry: hint, if it sent one
		// No timeout: the body never ends. The transport is the client's, which
		// may be one that checks whom it connects to (lite_key.go).
		resp, err := (&http.Client{Transport: c.http.Transport, CheckRedirect: sameOriginRedirect}).Do(req)
		if errors.Is(err, errRedirectOrigin) { // asking again gets the same answer
			status("refused: " + err.Error())
			return
		}
		if err == nil && resp.StatusCode == http.StatusOK {
			refreshed = false
			var closed *closedFrame
			first := true
			_ = parseSSE(resp.Body, func(ev sseEvent) {
				if first { // a frame arrived: the link is up again, whatever was said while it was down
					first = false
					status("live")
				}
				if ev.ID != "" {
					last = ev.ID
				}
				if ev.Event == "closed" {
					closed = &closedFrame{retry: ev.Retry}
					_ = json.Unmarshal(ev.Data, closed)
				}
				fn(ev)
			})
			resp.Body.Close()
			if time.Since(began) >= streamSteady {
				backoff = streamBackoffMin
			}
			if closed != nil {
				switch {
				case closed.Reason == "access_revoked":
					// The contract: do not reconnect, the next connect is refused.
					status("refused: access revoked")
					return
				case closed.Reason == "credential_expired" || closed.Action == "refresh_credential":
					fresh = true // re-read the credential (a helper refreshes, a key file is read again)
				}
				wait = min(closed.retry, streamBackoffMax) // a hint, not a lock: an hour would leave the view "reconnecting" for an hour
			}
		} else if resp != nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			// A server without the stream says so once, in the same words as
			// every other route it does not serve; retrying will not add it.
			if code, detail := parseErrorEnvelope(b); routeNotServed(resp.StatusCode, code, detail) {
				status("refused: " + notServedMessage(c.origin(), http.MethodGet, "/graphs/"+graphID+"/stream", resp.StatusCode))
				return
			}
			// A 401 gets one reconnect with fresh headers (an expired OAuth
			// token); a second 401 in a row, or a 404, is final.
			if resp.StatusCode == http.StatusUnauthorized && !refreshed {
				refreshed = true
				continue
			}
			if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
				status("refused " + strconv.Itoa(resp.StatusCode))
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		status("reconnecting")
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(backoff, wait)):
		}
		backoff = min(backoff*2, streamBackoffMax)
	}
}
