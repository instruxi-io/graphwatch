package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// otherOrigin is a loopback server on another port that counts what reaches it.
func otherOrigin(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(`{"data":{}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func redirectTo(t *testing.T, to string, code int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, to+r.URL.Path, code)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAPIRefusesRedirectToAnotherOrigin(t *testing.T) {
	other, hits := otherOrigin(t)
	for _, code := range []int{301, 302, 303, 307, 308} {
		c := newClient(redirectTo(t, other.URL, code).URL, apiKey("dummy-key"))
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			var body any
			if method == http.MethodPost {
				body = map[string]string{"a": "b"}
			}
			err := c.do(context.Background(), method, "/graphs/g1", body, nil)
			if err == nil || !strings.Contains(err.Error(), errRedirectOrigin.Error()) {
				t.Errorf("%s %d: err %v", method, code, err)
			} else if strings.Contains(err.Error(), "dummy-key") {
				t.Errorf("the error names the key: %v", err)
			}
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the other origin was asked %d times", n)
	}
}

func TestAPIFollowsRedirectWithinTheOrigin(t *testing.T) {
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/moved") {
			http.Redirect(w, r, r.URL.Path+"/moved", http.StatusTemporaryRedirect)
			return
		}
		key = r.Header.Get("X-API-Key")
		w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()
	if err := newClient(srv.URL, apiKey("dummy-key")).do(context.Background(), http.MethodGet, "/graphs/g1", nil, nil); err != nil {
		t.Fatal(err)
	}
	if key != "dummy-key" {
		t.Errorf("the key did not follow within the origin: %q", key)
	}
}

// The stream has its own client. A refused redirect ends it: the next connect
// would get the same answer.
func TestStreamRefusesRedirectToAnotherOrigin(t *testing.T) {
	other, hits := otherOrigin(t)
	c := newClient(redirectTo(t, other.URL, http.StatusFound).URL, apiKey("dummy-key"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var said []string
	c.streamFrom(ctx, "g1", "", func(sseEvent) {}, func(s string) { said = append(said, s) })
	if ctx.Err() != nil || len(said) != 1 || !strings.HasPrefix(said[0], "refused: ") {
		t.Errorf("status %q, ctx %v", said, ctx.Err())
	}
	if hits.Load() != 0 {
		t.Error("the other origin was asked")
	}
}

// A 307 or 308 resends the body, which at the OAuth endpoints is a token.
func TestOAuthRefusesRedirectToAnotherOrigin(t *testing.T) {
	other, hits := otherOrigin(t)
	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		srv := redirectTo(t, other.URL, code)
		ctx, hc := context.Background(), newOAuthHTTP()
		_, derr := discover(ctx, hc, srv.URL)
		_, _, terr := postToken(ctx, hc, srv.URL+"/token", url.Values{"refresh_token": {"dummy-refresh"}})
		_, rerr := registerClient(ctx, hc, &oauthMeta{RegistrationEndpoint: srv.URL + "/register"}, "http://127.0.0.1/callback")
		for what, err := range map[string]error{"discover": derr, "token": terr, "register": rerr} {
			if err == nil || !strings.Contains(err.Error(), errRedirectOrigin.Error()) {
				t.Errorf("%s %d: err %v", what, code, err)
			}
		}
		s := &loginSession{Issuer: srv.URL, RevocationEndpoint: srv.URL + "/revoke", RefreshToken: "dummy-refresh", ClientID: "c"}
		if err := revoke(ctx, hc, s); err == nil || !strings.Contains(err.Error(), errRedirectOrigin.Error()) {
			t.Errorf("revoke %d: err %v", code, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the other origin was asked %d times", n)
	}
}

func TestSameOriginRedirect(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"https://api.example/a", "https://api.example/b", true},
		{"https://api.example/a", "https://API.example:443/b", true},
		{"https://api.example/a", "http://api.example/a", false},
		{"http://api.example/a", "https://api.example/a", false},
		{"https://api.example/a", "https://api.example:8443/a", false},
		{"https://api.example/a", "https://sub.api.example/a", false},
	} {
		from, _ := http.NewRequest(http.MethodGet, c.from, nil)
		to, _ := http.NewRequest(http.MethodGet, c.to, nil)
		if err := sameOriginRedirect(to, []*http.Request{from}); (err == nil) != c.ok {
			t.Errorf("%s to %s: %v", c.from, c.to, err)
		}
	}
	r, _ := http.NewRequest(http.MethodGet, "https://api.example/", nil)
	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = r
	}
	if sameOriginRedirect(r, via) == nil {
		t.Error("a redirect loop is never stopped")
	}
}
