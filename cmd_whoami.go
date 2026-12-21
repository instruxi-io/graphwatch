package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

func init() {
	register("whoami", "show the server and why, the account, tenant and role the API resolves, where the credential came from, and any credential kept from this server", runWhoami)
}

// whoami reads GET /status (operationId status): the service echoes the
// federated account, tenant and role v3 resolved for this credential.
func (c *client) status(ctx context.Context) (map[string]any, error) {
	var r struct {
		Data map[string]any `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/status", nil, &r); err != nil {
		return nil, err
	}
	if r.Data == nil {
		r.Data = map[string]any{}
	}
	return r.Data, nil
}

// pick returns the first non-empty string at any of the keys, looking at the
// top level and one level down (account/tenant objects), because the payload
// shape is the service's to evolve.
func pick(d map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := d[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case map[string]any:
			for _, n := range []string{"name", "slug", "email", "username", "id"} {
				if s, ok := v[n].(string); ok && s != "" {
					return s
				}
			}
		}
	}
	return "-"
}

// signedOutFix is the fix for the source the credential came from.
func signedOutFix(source string) string {
	switch {
	case source == sourceUnauthenticated && credHint != "":
		return credHint
	case strings.HasPrefix(source, "graphwatch login"):
		return "run graphwatch login"
	case len(source) >= 6 && source[:6] == "plugin":
		return "run graphwatch login (its own sign-in, which takes over from the plugin's), or /enforcer:login in Claude Code"
	case source == "GRAPH_AUTH_HELPER":
		return "run /enforcer:login, or check what GRAPH_AUTH_HELPER prints"
	case source == "--api-key-file":
		return "check the key in the --api-key-file"
	case source == "GRAPH_API_KEY" || source == "ENFORCER_API_KEY":
		return "check the " + source + " variable"
	}
	return "run graphwatch login, or check enforcer.api_key in ~/.enforcer/credentials.json"
}

func runWhoami(ctx context.Context, env *cliEnv, args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(env.errOut, "usage: graphwatch whoami")
		return exitUsage
	}
	d, err := env.client.status(ctx)
	// A server without GET /status (Graph Watch Lite, until it adds one) still
	// answered, so what this machine knows is shown and the rest is a line,
	// not a failure: the account is unknown, not refused.
	note := ""
	if notServed(err) {
		var ae *apiError
		errors.As(err, &ae)
		note = ae.msg + ", so the account behind the credential is not known"
		d, err = map[string]any{}, nil
	}
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.status == http.StatusUnauthorized {
			fmt.Fprintf(env.errOut, "graphwatch: signed out or key rejected (credential source: %s): %s\n",
				env.source, signedOutFix(env.source))
			return exitRuntime
		}
		return reportError(env.errOut, err)
	}
	if env.json {
		d["credential_source"] = env.source
		d["base_url"] = env.base
		d["base_url_source"] = baseSource(env)
		if note != "" {
			d["status_not_served"] = note
		}
		if len(env.auth.notSent) > 0 {
			var ns []map[string]string
			for _, w := range env.auth.notSent {
				ns = append(ns, map[string]string{"credential": w.what, "server": w.server})
			}
			d["not_sent"] = ns
		}
		b, _ := json.MarshalIndent(d, "", "  ")
		fmt.Fprintln(env.out, string(b))
		return exitOK
	}
	rows := [][]string{
		{"base url", env.base},
		{"server from", baseSource(env)},
		{"credential", env.source},
	}
	// A credential found on this machine but kept from this server, because
	// it belongs to another one: most often the hosted sign-in while the
	// shell points at a local app.
	for _, w := range env.auth.notSent {
		rows = append(rows, []string{"not sent: " + w.what, "for " + w.server})
	}
	rows = append(rows,
		[]string{"account", pick(d, "account", "email", "username", "account_id")},
		[]string{"tenant", pick(d, "tenant", "tenant_name", "tenant_id")},
		[]string{"role", pick(d, "role")},
	)
	env.table([]string{"FIELD", "VALUE"}, rows)
	if note != "" {
		fmt.Fprintln(env.out, note)
	}
	return exitOK
}

// baseSource names the input that picked the server; "" in a test that built
// its own cliEnv.
func baseSource(env *cliEnv) string {
	if env.auth.baseSource == "" {
		return "-"
	}
	return env.auth.baseSource
}
