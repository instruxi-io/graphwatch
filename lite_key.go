package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Graph Watch Lite's own key, kept to Lite.
//
// Lite keeps its key in the file "token" of its data directory and listens on
// a loopback port, which any user of the machine can bind once Lite has
// stopped. A view polls for hours, so whoever took the port next would be sent
// Lite's key. The check therefore sits where a connection is made: every
// connection of a client that carries Lite's key is checked before a byte of a
// request is written on it. A connection stays with the process that accepted
// it, so one that was checked needs no second look, and every reconnect is a
// new connection.
//
// On Linux the kernel says who holds the port (lite_key_linux.go). Elsewhere
// the standard library cannot ask, and the check is weaker
// (lite_key_other.go, lite_key_windows.go).

// liteGuard makes the connections of a client that carries Lite's key.
type liteGuard struct {
	token string // Lite's key file, symbolic links resolved
	// holder checks that the process run.json names holds addr, and returns a
	// number that stands for the listening socket (0 where there is none).
	holder func(run liteRun, addr netip.AddrPort, token string) (uint64, error)
	// askHealth is for a system whose holder cannot tell who has the port:
	// Lite's open Health call is made first, on the connection being checked.
	askHealth bool
}

// liteRun is what is read of run.json, which Lite writes beside its key when
// it starts and removes when it stops cleanly. Instance is absent before
// Lite had one.
type liteRun struct {
	PID      int    `json:"pid"`
	Port     int    `json:"port"`
	Instance string `json:"instance"`
}

const liteHealthTimeout = 5 * time.Second

// liteGuardFor returns the guard for a key file and a server, or nil when the
// key is not Lite's own or the server is not on this machine's loopback: those
// go out as they always have.
func liteGuardFor(keyPath, base string) *liteGuard {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return nil
	}
	if _, ok := loopbackHost(u.Hostname()); !ok {
		return nil
	}
	token := liteToken(keyPath)
	if token == "" {
		return nil
	}
	return &liteGuard{token: token, holder: liteHolder, askHealth: liteAskHealth}
}

// liteToken is the resolved path of a key file that is Lite's own, else "".
// Lite's data directory is known by what is in it, not by where it is
// (GWLITE_HOME moves it): the store, which is there while Lite is stopped too,
// or a run.json with a process and a port.
func liteToken(path string) string {
	p, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	if p, err = filepath.EvalSymlinks(p); err != nil || !strings.EqualFold(filepath.Base(p), "token") {
		return ""
	}
	if fi, err := os.Stat(filepath.Join(filepath.Dir(p), "core.db")); err == nil && fi.Mode().IsRegular() {
		return p
	}
	if _, err := readLiteRun(p); err == nil {
		return p
	}
	return ""
}

func readLiteRun(token string) (liteRun, error) {
	var run liteRun
	b, err := os.ReadFile(filepath.Join(filepath.Dir(token), "run.json"))
	if errors.Is(err, os.ErrNotExist) {
		return run, errors.New("Graph Watch Lite is not running (no run.json beside its key)")
	}
	if err != nil {
		return run, err
	}
	if json.Unmarshal(b, &run) != nil || run.PID <= 0 || run.Port <= 0 || run.Port > 65535 {
		return run, errors.New("Graph Watch Lite's run.json cannot be read")
	}
	return run, nil
}

// loopbackHost says whether a URL's host is this machine's loopback, and the
// address to dial for it. A name goes to 127.0.0.1, where Lite listens, so
// that what is checked and what is dialled cannot differ; so does 0.0.0.0,
// which connects to the loopback.
func loopbackHost(host string) (netip.Addr, bool) {
	v4 := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return v4, true
	}
	a, err := netip.ParseAddr(h)
	if err != nil {
		return netip.Addr{}, false
	}
	if a = a.Unmap(); a.IsUnspecified() {
		return v4, true
	}
	return a, a.IsLoopback()
}

// transport is http.DefaultTransport with the guard's connections and no
// proxy: a proxy would be sent the key.
func (g *liteGuard) transport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = g.dial
	return t
}

// dial connects to Lite or fails. The holder of the port is checked before and
// after connecting, and must be the same socket both times: a connection goes
// to whoever is listening when it is made, so checking only before would miss
// a port that changed hands in between, and checking only after would miss one
// that Lite took back.
func (g *liteGuard) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ip, ok := loopbackHost(host)
	if !ok {
		return nil, notSentToLite(fmt.Errorf("%s is not this computer", host))
	}
	addr, err := netip.ParseAddrPort(net.JoinHostPort(ip.String(), port))
	if err != nil {
		return nil, err
	}
	run, before, err := g.check(addr)
	if err != nil {
		return nil, notSentToLite(err)
	}
	conn, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, "tcp", addr.String())
	if err != nil {
		return nil, err
	}
	if g.askHealth {
		err = liteHealth(ctx, conn, addr, run.Instance)
	}
	if err == nil {
		var again liteRun
		var after uint64
		if again, after, err = g.check(addr); err == nil && (again != run || after != before) {
			err = fmt.Errorf("port %d changed hands while connecting", run.Port)
		}
	}
	if err != nil {
		conn.Close()
		return nil, notSentToLite(err)
	}
	return conn, nil
}

func notSentToLite(err error) error {
	return fmt.Errorf("Graph Watch Lite's key was not sent: %w", err)
}

// check reads run.json afresh, so a Lite that was restarted is found again.
func (g *liteGuard) check(addr netip.AddrPort) (liteRun, uint64, error) {
	run, err := readLiteRun(g.token)
	if err != nil {
		return run, 0, err
	}
	if run.Port != int(addr.Port()) {
		return run, 0, fmt.Errorf("it runs on port %d, not %d", run.Port, addr.Port())
	}
	mark, err := g.holder(run, addr, g.token)
	return run, mark, err
}

// liteHealth makes Lite's open Health call on conn, without a credential, and
// compares the instance id with run.json's. The id is public (anyone can ask
// Lite for it while it runs), so this finds another program on the port, not
// one that set out to pass for Lite.
func liteHealth(ctx context.Context, conn net.Conn, addr netip.AddrPort, instance string) error {
	deadline := time.Now().Add(liteHealthTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://"+addr.String()+"/gwlite.v1.SystemService/Health", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := req.Write(conn); err != nil {
		return fmt.Errorf("its health call failed: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return fmt.Errorf("its health call failed: %w", err)
	}
	const most = 64 << 10
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return fmt.Errorf("its health call failed: %w", err)
	}
	var health struct {
		Status   string `json:"status"`
		Instance string `json:"instance"`
	}
	if resp.StatusCode != http.StatusOK || len(b) > most || json.Unmarshal(b, &health) != nil ||
		health.Status == "" || health.Instance != instance {
		return errors.New("what answers on its port is not the Lite that wrote run.json")
	}
	// The connection is used for the real requests next, so it must be open
	// and hold nothing that would be read as the answer to one.
	if resp.Close || br.Buffered() > 0 {
		return errors.New("its health call did not leave the connection usable")
	}
	return conn.SetDeadline(time.Time{})
}
