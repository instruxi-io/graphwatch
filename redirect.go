package main

import (
	"errors"
	"fmt"
	"net/http"
)

// errRedirectOrigin marks a redirect that was refused because it leaves the
// origin the request was made to.
var errRedirectOrigin = errors.New("refusing a redirect to another origin")

// sameOriginRedirect is the CheckRedirect of every client that carries a
// credential. net/http drops Authorization when a redirect leaves the host,
// but not X-API-Key or whatever headers an auth helper prints, and a 307 or
// 308 resends the body, which on the token endpoint is the refresh token. So
// a redirect is followed only within the origin first asked: same scheme,
// host and port.
func sameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if from, to := via[0].URL.String(), req.URL.String(); !sameOrigin(from, to) {
		return fmt.Errorf("%w (%s sent us to %s); if that is the right server, set it as the base URL", errRedirectOrigin, originOf(from), originOf(to))
	}
	if len(via) >= 10 { // net/http's own limit, which a CheckRedirect replaces
		return errors.New("stopped after 10 redirects")
	}
	return nil
}
