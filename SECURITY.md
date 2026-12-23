# Security policy

## Reporting a vulnerability

Report a vulnerability privately through GitHub:
[Report a vulnerability](https://github.com/instruxi-io/graphwatch/security/advisories/new).
Please do not open a public issue for it. Include the version
(`graphwatch --version`), the platform, and the steps that reproduce it.

Vulnerabilities in the Enforcer Graph service or its API, rather than in this
client, go through the same form; we will route them.

## Supported versions

Only the latest release is supported. Fixes ship as a new release; upgrade by
downloading it or with `go install github.com/instruxi-io/graphwatch@latest`.

## What graphwatch does on your machine

- It sends requests only to the API origin (`--base`, `GRAPH_BASE_URL`,
  `ENFORCER_BASE_URL`, the `enforcer` plugin's saved `base_url`, else
  `https://api.instruxi.dev`). It has no telemetry and no update check.
- It sends a credential only to the server it belongs to: `ENFORCER_API_KEY`
  to `ENFORCER_BASE_URL`'s server (else the one in use), the plugin's saved
  sign-in to the server it was saved for. With no credential for the server in
  use it calls it unauthenticated and says so; see the README's "Server and
  credentials". Graph Watch Lite's own key file, used with a loopback address,
  is sent only on a connection checked to be Lite's; the README says what that
  check can tell on each system.
- It never prints a key, token or `Authorization` header, and never writes a
  credential file. `GRAPH_AUTH_HELPER` runs the command you give it, through
  `sh -c`, to obtain request headers.
- Every command is read-only except `decide`, `resolve`, `attend` (only when you
  type an answer) and `--demo` (creates and works a graph in your workspace).
- It follows a redirect only within the origin it asked (scheme, host and
  port), so no credential header and no refresh token goes to another server.
- Text from the API is printed with control characters and bidirectional
  overrides escaped, and drawn in the full-screen views without them, so a
  hostile graph title cannot drive your terminal.

## Verifying a release

Each release binary carries a SLSA build provenance attestation and a line in
`SHA256SUMS`:

```bash
gh attestation verify graphwatch-linux-amd64 --repo instruxi-io/graphwatch
grep graphwatch-linux-amd64 SHA256SUMS | sha256sum -c
```

Releases are built by `.github/workflows/release.yml` from the tagged commit,
after `go vet`, the tests and `govulncheck` pass.
