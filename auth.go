package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// credential supplies the headers that authenticate a request. It never logs
// or returns anything but the headers themselves.
//
// fresh asks for new headers after a 401: an OAuth access token expires, and
// the helper refreshes it (the refresh_token grant) the next time it runs.
type credential interface {
	headers(ctx context.Context, fresh bool) (map[string]string, error)
}

// apiKey is the long-lived X-API-Key from GRAPH_API_KEY.
type apiKey string

func (k apiKey) headers(context.Context, bool) (map[string]string, error) {
	return map[string]string{"X-API-Key": string(k)}, nil
}

// keyFile is --api-key-file. It is read at start and read again when fresh
// headers are asked for (after a 401, or a stream closed with
// credential_expired), so a key replaced in the file is picked up without a
// restart. A file that cannot be read then, or is empty, keeps the old key.
type keyFile struct {
	path string
	lite *liteGuard // set when the key is Graph Watch Lite's own: see lite_key.go
	mu   sync.Mutex
	key  string
}

func (k *keyFile) headers(_ context.Context, fresh bool) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if fresh {
		if b, err := os.ReadFile(k.path); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				k.key = s
			}
		}
	}
	return map[string]string{"X-API-Key": k.key}, nil
}

// helper runs a command that prints the auth headers as a JSON object, e.g.
// the enforcer plugin's bin/enforcer-headers.mjs, which reads the OAuth
// session /enforcer:login saved in ~/.enforcer/credentials.json and refreshes
// it when it is close to expiry. The same helper Claude Code runs for the
// Enforcer MCP server, so one sign-in covers both. Run through `sh -c` so a
// `~` or quoted path in GRAPH_AUTH_HELPER works as typed.
type helper struct {
	cmd string
	env []string // nil: this process's environment

	mu     sync.Mutex
	cached map[string]string
}

func (h *helper) headers(ctx context.Context, fresh bool) (map[string]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cached != nil && !fresh {
		return h.cached, nil
	}
	got, err := runHelper(ctx, h.cmd, h.env)
	if err != nil {
		// Drop the cache: it holds the headers the server just refused (fresh
		// is only asked for after a 401). Keeping them meant a helper that
		// could no longer run (a plugin update removed the version directory
		// its path named) left graphwatch resending a dead token every tick
		// for hours while the machine's own sign-in was fine.
		h.cached = nil
		return nil, err
	}
	h.cached = got
	return got, nil
}

// errSignedOut is what an empty helper answer means: the enforcer helper
// prints {} when there is no session (or its refresh failed).
var errSignedOut = errors.New("the auth helper returned no headers — signed out? run graphwatch login (or /enforcer:login in Claude Code)")

func runHelper(ctx context.Context, cmd string, env []string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Env = env
	var out, stderr bytes.Buffer
	c.Stdout, c.Stderr = &out, &stderr
	if err := c.Run(); err != nil {
		// stderr only: stdout may hold a token.
		return nil, fmt.Errorf("auth helper failed: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	var raw map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &raw); err != nil {
		return nil, errors.New("auth helper did not print a JSON object of headers")
	}
	h := map[string]string{}
	for k, v := range raw {
		if s, ok := v.(string); ok && s != "" {
			h[k] = s
		}
	}
	if len(h) == 0 {
		return nil, errSignedOut
	}
	return h, nil
}

// envLookup reads one environment variable; os.LookupEnv in the program, a map
// in tests, so resolution never depends on the environment it was tested in.
type envLookup func(string) (string, bool)

// authFlags are the command-line inputs to resolution. There is deliberately
// no --api-key flag: argv is visible to every user through ps.
type authFlags struct {
	apiKeyFile string // --api-key-file
	base       string // --base
}

const defaultBaseURL = "https://api.instruxi.dev"

// credentialSources is the resolution order, in words, for the error a user
// sees when none of them yields a credential.
var credentialSources = []string{
	"--api-key-file <path>",
	"GRAPH_AUTH_HELPER (a command printing auth headers as JSON)",
	"GRAPH_API_KEY",
	"ENFORCER_API_KEY (for ENFORCER_BASE_URL's server when that is set)",
	"graphwatch login (its own browser sign-in, kept in ~/.config/graphwatch; $GRAPHWATCH_CONFIG_DIR overrides)",
	"the enforcer plugin's sign-in (~/.claude/plugins/cache/*/enforcer/*/bin/enforcer-headers.mjs), for the server it was saved for",
	"enforcer.api_key in ~/.enforcer/credentials.json ($ENFORCER_HOME overrides the directory), for the server it was saved for",
}

// sourceUnauthenticated is the credential source when every credential on
// the machine belongs to another server than the one in use.
const sourceUnauthenticated = "none (unauthenticated)"

// authInfo is what resolution decided, in words, for whoami and the error
// messages. It never carries key or token text.
type authInfo struct {
	base       string // the server every request goes to
	baseSource string // which input named it
	source     string // the credential's source label
	// notSent lists the credentials that were found but withheld because they
	// belong to another server.
	notSent []withheld
	// hint is the fix when the server is called unauthenticated.
	hint string
}

// withheld is a credential found on this machine and kept from the server in
// use because it belongs to another one.
type withheld struct{ what, server string }

func (w withheld) String() string { return w.what + " (for " + w.server + ")" }

// unauthenticated sends no credential: every one this machine has belongs to
// another server, and a credential is never sent to a server it is not for.
type unauthenticated struct{}

func (unauthenticated) headers(context.Context, bool) (map[string]string, error) {
	return map[string]string{}, nil
}

// resolveCredential picks the one credential graphwatch uses, first match
// wins, in the order of credentialSources. source is a label for the user and
// never carries key or token text. An OAuth session is only ever reached
// through the plugin's helper: the helper rotates a single-use refresh token
// and writes it back, so graphwatch refreshing it itself, or writing
// credentials.json, would sign the plugin out.
func resolveCredential(env envLookup, home string, flags authFlags) (cred credential, source string, base string, err error) {
	cred, info, err := resolveAuth(env, home, flags)
	return cred, info.source, info.base, err
}

// resolveAuth is resolveCredential with the reasons kept.
//
// One process talks to one server, and a credential is sent only to the
// server it belongs to, the same rules the enforcer plugin follows
// (src/credentials.mjs, environmentKey and boundCredentials):
//
//   - ENFORCER_API_KEY belongs to ENFORCER_BASE_URL's server when that is
//     set, else to the server in use. So a shell set up for a local app
//     (both variables naming it) never sends the app's key to the hosted
//     service, even when --base or GRAPH_BASE_URL points elsewhere.
//   - the plugin's saved sign-in (its helper and enforcer.api_key) belongs to
//     the server it was saved for: its base_url, else its token endpoint's
//     origin, else the hosted service. It is never sent to a local app.
//   - graphwatch login keeps one session per server already.
//   - GRAPH_API_KEY and GRAPH_AUTH_HELPER name no server: they are used as
//     given, except when the environment points at another server than this
//     machine's own and brings that server's ENFORCER_API_KEY. GRAPH_API_KEY
//     is then most likely the usual server's key, and ENFORCER_API_KEY wins
//     (the plugin's graphEnvKey). A GRAPH_AUTH_HELPER that runs the plugin's
//     own header helper is the saved sign-in and is bound like it.
//   - --api-key-file is named on the command line, beside --base, and is
//     sent to the server in use. Graph Watch Lite's own key, on the
//     loopback, is sent only on connections checked to be Lite's
//     (lite_key.go).
//
// A server none of the credentials found belongs to is called
// unauthenticated, with a hint saying which were withheld and why.
func resolveAuth(env envLookup, home string, flags authFlags) (credential, authInfo, error) {
	get := func(k string) string {
		v, _ := env(k)
		return strings.TrimSpace(v)
	}
	file := readEnforcerCredentials(get, home)
	var info authInfo
	info.base, info.baseSource = resolveBaseURLFrom(get, flags, file)
	base := info.base

	// ENFORCER_API_KEY's server: the one the environment names, else the one in use.
	envServer := strings.TrimRight(get("ENFORCER_BASE_URL"), "/")
	if envServer == "" {
		envServer = base
	}
	enfKey := get("ENFORCER_API_KEY")
	enfKeyHere := enfKey != "" && sameOrigin(envServer, base)
	if enfKey != "" && !enfKeyHere {
		info.notSent = append(info.notSent, withheld{"ENFORCER_API_KEY", envServer})
	}

	// The saved sign-in's server, and whether it is this one.
	home0 := file.home()
	savedHere := file.boundTo(base)
	pluginHelper, pluginVersion := findPluginHelper(home)
	if file.hasSaved() && !savedHere {
		info.notSent = append(info.notSent, withheld{"saved sign-in", home0})
	}
	// A helper the plugin wrote is run for the server in use, without a key
	// that belongs to another one, so a version that binds credentials itself
	// answers for the right server, and one that does not cannot pass the key on.
	helperEnv := childEnv(base, !enfKeyHere)

	// The environment points away from this machine's own server and brings
	// that server's key: GRAPH_API_KEY and GRAPH_AUTH_HELPER are the usual
	// server's, and the key in the environment wins over them.
	redirected := get("ENFORCER_BASE_URL") != "" && !sameOrigin(get("ENFORCER_BASE_URL"), file.configured())

	done := func(c credential, source string) (credential, authInfo, error) {
		info.source = source
		return c, info, nil
	}

	if flags.apiKeyFile != "" {
		b, err := os.ReadFile(flags.apiKeyFile)
		if err != nil {
			return nil, info, fmt.Errorf("--api-key-file: %w", err)
		}
		key := strings.TrimSpace(string(b))
		if key == "" {
			return nil, info, fmt.Errorf("--api-key-file %s is empty", flags.apiKeyFile)
		}
		return done(&keyFile{path: flags.apiKeyFile, key: key, lite: liteGuardFor(flags.apiKeyFile, base)}, "--api-key-file")
	}
	if redirected && enfKeyHere {
		return done(apiKey(enfKey), "ENFORCER_API_KEY")
	}
	if cmd := get("GRAPH_AUTH_HELPER"); cmd != "" {
		if !runsPluginHelper(cmd) || savedHere {
			return done(&helper{cmd: cmd, env: helperEnv}, "GRAPH_AUTH_HELPER")
		}
		info.notSent = append(info.notSent, withheld{"GRAPH_AUTH_HELPER", home0})
	}
	if key := get("GRAPH_API_KEY"); key != "" {
		return done(apiKey(key), "GRAPH_API_KEY")
	}
	if enfKeyHere {
		return done(apiKey(enfKey), "ENFORCER_API_KEY")
	}
	if dir := loginDir(get, home); dir != "" {
		if store, err := readLoginStore(dir); err == nil {
			if s := store.Sessions[base]; s != nil && (s.AccessToken != "" || s.RefreshToken != "") {
				label := "graphwatch login"
				if s.Account != "" {
					label += " (" + s.Account + ")"
				}
				return done(&loginCredential{dir: dir, base: base, hc: newOAuthHTTP()}, label)
			}
			for _, other := range sortedKeys(store.Sessions) {
				if s := store.Sessions[other]; s != nil && (s.AccessToken != "" || s.RefreshToken != "") {
					info.notSent = append(info.notSent, withheld{"graphwatch login", other})
				}
			}
		}
	}
	if savedHere {
		if pluginHelper != "" {
			return done(&helper{cmd: "node " + shellQuote(pluginHelper), env: helperEnv},
				"plugin sign-in (enforcer "+pluginVersion+" helper)")
		}
		if file.Enforcer.APIKey != "" {
			return done(apiKey(file.Enforcer.APIKey), "~/.enforcer/credentials.json (enforcer.api_key)")
		}
	}
	if len(info.notSent) > 0 {
		info.source = sourceUnauthenticated
		info.hint = unauthenticatedHint(base, info.notSent)
		return unauthenticated{}, info, nil
	}
	var b strings.Builder
	b.WriteString("graphwatch: no credential found. Looked, in order, at:\n")
	for i, s := range credentialSources {
		fmt.Fprintf(&b, "  %d. %s\n", i+1, s)
	}
	b.WriteString("Run graphwatch login, sign in with /enforcer:login in Claude Code, or set GRAPH_API_KEY.")
	return nil, info, errors.New(b.String())
}

// unauthenticatedHint says why no credential is sent and how to give one.
func unauthenticatedHint(base string, notSent []withheld) string {
	var each []string
	for _, w := range notSent {
		each = append(each, w.String())
	}
	return "no credential for " + base + "; not sent, because each belongs to another server: " +
		strings.Join(each, "; ") +
		". Sign in to this server (graphwatch login --base " + base + "), or set ENFORCER_BASE_URL=" + base +
		" with ENFORCER_API_KEY=<its key>"
}

// childEnv is the environment a header helper runs in: ENFORCER_BASE_URL set
// to the server in use, and ENFORCER_API_KEY left out when it belongs to
// another server.
func childEnv(base string, dropKey bool) []string {
	var out []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "ENFORCER_BASE_URL=") || (dropKey && strings.HasPrefix(kv, "ENFORCER_API_KEY=")) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "ENFORCER_BASE_URL="+base)
}

// runsPluginHelper: a GRAPH_AUTH_HELPER pointed at the plugin's header helper
// prints the plugin's saved sign-in, so it is that sign-in's to bind.
func runsPluginHelper(cmd string) bool { return strings.Contains(cmd, "enforcer-headers") }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// resolveBaseURL: --base, GRAPH_BASE_URL, ENFORCER_BASE_URL, the plugin's
// saved base_url, then the public API.
func resolveBaseURL(get func(string) string, flags authFlags, file enforcerCredentials) string {
	b, _ := resolveBaseURLFrom(get, flags, file)
	return b
}

// resolveBaseURLFrom is resolveBaseURL with the input that named the server.
//
// GRAPH_BASE_URL comes before ENFORCER_BASE_URL because it is the narrower
// setting: it names graphwatch's (the graph API's) server only, where
// ENFORCER_BASE_URL names the server of every Enforcer tool in the shell. The
// plugin orders them the same way (its GRAPH_BASE_URL overrides the graph URL
// it derives from ENFORCER_BASE_URL), and its dispatcher sets both to one
// server when it prints a graphwatch command, so either order reaches it.
func resolveBaseURLFrom(get func(string) string, flags authFlags, file enforcerCredentials) (string, string) {
	saved := file.Enforcer.BaseURL
	if saved != "" && !safeBase(saved, get) {
		saved = "" // a planted file must not name the server
	}
	for _, c := range []struct{ url, source string }{
		{flags.base, "--base"},
		{get("GRAPH_BASE_URL"), "GRAPH_BASE_URL"},
		{get("ENFORCER_BASE_URL"), "ENFORCER_BASE_URL"},
		{saved, "the enforcer plugin's saved base_url"},
	} {
		if b := strings.TrimRight(strings.TrimSpace(c.url), "/"); b != "" {
			return b, c.source
		}
	}
	return defaultBaseURL, "default"
}

// originOf is the scheme, host and port of a URL, what "the same server"
// means everywhere; "" when it is not an absolute URL. Default ports are
// dropped, as a browser's URL.origin does.
func originOf(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Scheme == "" || p.Host == "" {
		return ""
	}
	scheme, host := strings.ToLower(p.Scheme), strings.ToLower(p.Host)
	if (scheme == "https" && strings.HasSuffix(host, ":443")) || (scheme == "http" && strings.HasSuffix(host, ":80")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	return scheme + "://" + host
}

func sameOrigin(a, b string) bool { o := originOf(a); return o != "" && o == originOf(b) }

// safeBase: a saved server may be any https origin, plain http on the
// loopback, or the origin the environment names (ENFORCER_BASE_URL). The
// plugin's isSafeBase.
func safeBase(u string, get func(string) string) bool {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Host == "" {
		return false
	}
	if p.Scheme == "https" {
		return true
	}
	if e := get("ENFORCER_BASE_URL"); e != "" && sameOrigin(u, e) {
		return true
	}
	switch p.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return p.Scheme == "http"
	}
	return false
}

// enforcerCredentials is the part of the plugin's credentials.json graphwatch
// reads. The oauth tokens are left alone on purpose: only the helper touches
// them; graphwatch reads which server they belong to.
type enforcerCredentials struct {
	Enforcer struct {
		APIKey  string `json:"api_key"`
		BaseURL string `json:"base_url"`
		OAuth   struct {
			AccessToken   string `json:"access_token"`
			TokenEndpoint string `json:"token_endpoint"`
		} `json:"oauth"`
	} `json:"enforcer"`

	get         func(string) string
	legacySaved bool // only the governor's older file holds a sign-in
}

// hasSaved: the file holds a key or a sign-in.
func (c enforcerCredentials) hasSaved() bool {
	return c.Enforcer.APIKey != "" || c.Enforcer.OAuth.AccessToken != "" || c.legacySaved
}

// savedServer is the server the saved credential was saved for: its base_url
// (when it is one that may be used), else its token endpoint's origin; ""
// when it names none.
func (c enforcerCredentials) savedServer() string {
	if c.Enforcer.BaseURL != "" {
		if c.get != nil && safeBase(c.Enforcer.BaseURL, c.get) {
			return strings.TrimRight(c.Enforcer.BaseURL, "/")
		}
		return ""
	}
	return originOf(c.Enforcer.OAuth.TokenEndpoint)
}

// home is the server the saved credential belongs to, for messages.
func (c enforcerCredentials) home() string {
	if s := c.savedServer(); s != "" {
		return s
	}
	if c.Enforcer.BaseURL != "" {
		return c.Enforcer.BaseURL + " (a server that may not be used)"
	}
	return defaultBaseURL
}

// configured is the server this machine is set up for, whatever the
// environment says: the saved sign-in's, else the hosted service.
func (c enforcerCredentials) configured() string {
	if s := c.savedServer(); s != "" {
		return s
	}
	return defaultBaseURL
}

// boundTo: the saved credential may be sent to base. With nothing saved there
// is nothing to keep apart; a base_url that may not be used binds it to no
// server at all.
func (c enforcerCredentials) boundTo(base string) bool {
	if !c.hasSaved() {
		return true
	}
	if c.Enforcer.BaseURL != "" && c.savedServer() == "" {
		return false
	}
	own := c.savedServer()
	if own == "" {
		own = defaultBaseURL
	}
	return sameOrigin(base, own)
}

// readEnforcerCredentials reads, never writes, $ENFORCER_HOME/credentials.json
// (default ~/.enforcer). A missing or unreadable file is no credential, not an
// error: it is the last of several places to look.
//
// When that file holds no sign-in, the plugin's helper still reads the
// governor's older file ($GOVERNOR_HOME, default ~/.enforcer-governor); its
// server is read from there so the helper is bound to it too. Its key is not
// used: graphwatch never read that file for one.
func readEnforcerCredentials(get func(string) string, home string) enforcerCredentials {
	c := enforcerCredentials{get: get}
	dir := get("ENFORCER_HOME")
	if dir == "" && home != "" {
		dir = filepath.Join(home, ".enforcer")
	}
	if dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, "credentials.json")); err == nil {
			_ = json.Unmarshal(b, &c)
		}
	}
	if c.hasSaved() {
		return c
	}
	legacy := get("GOVERNOR_HOME")
	if legacy == "" && home != "" {
		legacy = filepath.Join(home, ".enforcer-governor")
	}
	if legacy == "" {
		return c
	}
	var l enforcerCredentials
	if b, err := os.ReadFile(filepath.Join(legacy, "credentials.json")); err == nil && json.Unmarshal(b, &l) == nil && l.hasSaved() {
		c.Enforcer.BaseURL, c.Enforcer.OAuth = l.Enforcer.BaseURL, l.Enforcer.OAuth
		c.legacySaved = true
	}
	return c
}

// findPluginHelper returns the enforcer plugin's header helper of the highest
// installed version, compared numerically so 1.10.0 beats 1.9.0, across every
// marketplace in the Claude Code plugin cache.
func findPluginHelper(home string) (path, version string) {
	if home == "" {
		return "", ""
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".claude", "plugins", "cache", "*", "enforcer", "*", "bin", "enforcer-headers.mjs"))
	for _, m := range matches {
		v := filepath.Base(filepath.Dir(filepath.Dir(m)))
		if path == "" || compareVersions(v, version) > 0 {
			path, version = m, v
		}
	}
	return path, version
}

// compareVersions compares dotted versions part by part as numbers. A part
// with no leading digits counts as 0; a pre-release suffix ("1.2.0-rc1") is
// ignored, which is close enough for picking an installed plugin.
func compareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = leadingInt(pa[i])
		}
		if i < len(pb) {
			y = leadingInt(pb[i])
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return strings.Compare(a, b)
}

func leadingInt(s string) int {
	s = strings.TrimPrefix(s, "v")
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// shellQuote quotes a path for `sh -c`, which the helper runs through.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
