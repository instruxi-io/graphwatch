# AGENTS.md: working in graphwatch

One page. Read it once, then work.

## What this repository is

graphwatch, a command-line client for a plan held in Enforcer Graph, extracted
from the service's own tree so it can be read, run and changed without the
service, plus its demos:

- the repository root: `graphwatch`, a Go module (`github.com/instruxi-io/graphwatch`).
  Standard library only, on purpose. `go run . --demo --layout mycelium` is an
  offline demo that needs no API and no key; `--graph <id>` watches a real
  graph; `--demo` alone creates and works one in your workspace.
- `demos/graph-live/`: a browser viewer in React. Watch mode reads and listens and
  never writes. Demo mode creates a `demo-<scenario>-<time>` graph and drives
  it through the API as a set of harnesses would.
- `mods/graphwatch/`: a panel for the Herdr desktop app. It reads and answers
  through the `graphwatch` command, never the API, and never reads a key.
  New plan and Run go through `gwlite` and `enforcer`; its `README.md` says
  how to check it.

Both draw the same thing: nodes as dots coloured by the server's `work_state`,
edges flipped so work flows down and out, heat for activity.

## Run and verify

```bash
go build ./... && go vet ./... && go test ./...
node --test "mods/**/*.test.js" "mods/**/*.test.mjs"
cd demos/graph-live && GITHUB_TOKEN=$(gh auth token) npm ci && npm run typecheck && npm run build
```

`npm run build` needs no API key. `npm run dev` refuses to start without
`GRAPH_API_KEY`, by design: the Vite dev server proxies `/api/v1/graph` to the
real API and adds the key there, so the key never reaches the bundle or the
browser. Do not move the key into client code.

The golden tests at the root compare the layered layout (four frames),
the mycelium demo frames (mid-growth and settled, particles removed) and the
small panes (`testdata/small_panes.txt`: what `--layout auto` draws at 60 by 20
and 40 by 12, and the one line under 40 by 10) against text files in
`testdata/`. `TestPaneUnderPTY` runs the built binary under util-linux
`script` at 50 by 15, resizes it and hangs it up; it skips where `script` is
missing and under `-short`. Growth is seeded from node ids with no clock and no
randomness; if you change what is drawn, regenerate the goldens on purpose
(`go test ./... -run GoldenPinned -update`)
and say so in the commit.

## Rules that are not obvious

1. **A `requires` edge points FROM the dependent TO its prerequisite.** Both
   viewers flip it once, in one place (`layout.go`,
   `demos/graph-live/src/live.ts`). Flip it anywhere else and arrows reverse silently.
2. **Draw the server's `work_state`; never re-derive it** from status and edges.
   The service computes it in one SQL function and the viewers would disagree
   with it in exactly the cases that matter (reclaims, verifying, held).
   In `graphwatch` one function, `stepLook` (`look.go`), decides how a step is
   drawn for every layout and count: the frontier's `held` entry first, then
   the statuses with their own look, then `work_state`, and the old
   derivation only when a server sends no `work_state` (and the view says so).
   The held marker ⟨ ⟩ and the inspector's HELD line read its class too
   (`view.marked`), never the status alone.
   The dispatcher's lease (`dispatcher-lease`, type `ops`) is never a step.
3. **Every event means refetch.** The stream is a clock, not a data source. Its
   frames are thin; the viewers invalidate and re-read `/nodes` and `/edges`.
   A keepalive (`:`) is not an event: it re-reads nothing.
   **What needs a person is the server's list, read once** (`collectInbox`,
   `cmd_inbox.go`): open review rows with each row's own `actions`, the gates
   on `GET /frontier`, its `held` entries (`gate_held` is decided again; any
   other with no review row is shown with no action). Every count of it is its
   length. Work it out locally only when the server sends no `held` list
   (absent, not empty) or answers `409 graph_not_acyclic` (a graph in mode
   `graph` has no frontier), and say so on screen. Never offer a guessed action:
   a kind with no row actions and no table entry is answered in the app.
   **One rule for a row's actions** (`actionsFor`, `cmd_inbox.go`): an
   `actions` field that is there and empty (or blank words only) means nothing
   resolves the item now, so no command is offered and `resolve` refuses any
   word (a word a non-empty list leaves out too; `merge --into` is the one
   exception, which the service takes with a target); a field that is not
   there (or `null`) means the kind's table. The two are told apart by a nil
   slice against a non-nil empty one, from the decoder (`apiReviewItem.Actions`)
   to `inboxEntry.Actions` and its `--json`: keep it so in any new code that
   copies or marshals a row. The plugin's dispatch status follows the same rule.
   The kind table (`kindActions`) is checked against `testdata/dagspec`, a
   copy of enforcer-dag's `spec/statuses.json`; refresh it with
   `scripts/sync-dagspec.sh <enforcer-dag checkout> [commit]`, never by hand.
   **Answering needs the value the server wants** (`review_answers.go`):
   `continue` on a `node_over_cap` item needs `--max-turns` and/or `--max-usd`,
   on Lite's `graph_over_budget` a `--token-budget`; `resolve` refuses it
   without, in the server's own sentence (copied from a running Lite core and
   from the hosted source, never reworded, and never written without the figure
   it carries), and `attend` and the watch view ask for it after showing the
   row's current cap and usage. A figure on a `node_over_cap` item must also
   take the step out of being over its cap (`notRaisedSentence`, from the row's
   `over_cap`, read tolerantly): both servers take any positive cap, and one
   that does not is cleared only for the next heartbeat to mark the step over
   again. Three refusals, each naming what to go above: a figure not above the
   cap in force (the row's `caps` are the graph's `node_caps`, not the cap in
   force after a person has raised it; the cap in force is the one the row's
   `reason` names, `max_turns 3 exceeded: 5 turns`, so the larger of the two is
   held against); a figure below what the run used (the servers mark a step over
   when usage is above the cap, so a figure equal to usage is let through); and
   the figure the `reason` names left out, since a raise applies figure by
   figure. A figure the row gives nothing to hold it against, or a shape not
   understood, is sent and the server answers. The watch view refuses at the
   text step and again at `y` (through `resolve`, from a fresh read).
   `approve` on `route_undecided` (hosted only)
   asks for the profile. A flag that does not belong to the action is a usage
   error.
   **Ids in tables are usable ids** (`ids.go`): the shortest prefix that is
   unique among the rows listed (before `--limit` cuts any), never under 8
   characters, with Lite's `<kind>:` left off while the kind has its own column.
   `resolve`, `review show` and `decide` take it back (an exact id first, else a
   prefix of 4 or more characters: open items before resolved ones, and gates
   that need a decision, as `collectInbox` lists them, before gates that do not;
   an ambiguous prefix lists the candidates whole and sends nothing). Any new
   table that prints an id the person is meant to paste goes through
   `tableIDs`.
   **A decision says what it released, not what is ready** (`runDecide`): the
   server's answer is the frontier after it, every step that can be claimed now
   (Lite's lists person steps and ignores the token budget). `decide` takes what
   was claimable before from the nodes it read to find the gate: the steps the
   server draws as `looking_for_work`. It does not read `GET /frontier` for
   that, which leaves person steps out and is empty over budget, so it is not
   the set to subtract. It prints the difference as `released N:`, `nothing new
   is ready to claim` when there is none, or, when the nodes carry no
   `work_state`, the whole list as `ready to claim now (N):`. `--json` prints the
   server's answer as it came. A step that became claimable between the read and
   the decision is listed too.
4. **Watch mode writes only when a person answers: an explicit keystroke and a
   y/N confirm, through the same calls as attend. `--read-only` makes it write
   nothing.** (graphwatch's watch view: `a`, then `y`, through `sendAnswer`.)
   graph-live's Watch mode writes nothing: the demo driver is the only code
   there that calls a write, and only Demo mode calls into it. Keep
   `GRAPH_LIVE_LOG=1` useful: it prints method and path per proxied request so a
   reviewer can confirm Watch mode issues only GETs and the stream.
5. **Nothing is archived automatically.** A demo graph stays until a person
   archives it. Do not add cleanup that deletes graphs.
6. **No hand-written fetch in graph-live.** Reads and the driver's writes go
   through the generated `@instruxi-io/graph-hooks` functions. That is the point
   of the example. `graphwatch` is the opposite: a plain `net/http` client,
   because it must build with the standard library alone.
7. **Send only changed cells.** `graphwatch` diffs frames and quantises colours
   to 16 levels per channel so a cooling node stops repainting. A full repaint
   per frame was measured growing a terminal's memory by about 0.3 GB a minute.
8. **Never commit a key, a token or a transcript.** `.npmrc` reads `GITHUB_TOKEN`
   from the environment at install time and is committed without a value.
9. **Navigation commands are read-only.** Every `graphwatch` command other than
   `--demo`, `decide`, `resolve`, `attend`, `nodes claim` and the watch view
   issues GET only (`decide` and `resolve` record an answer with one POST,
   `nodes claim` claims one node with one POST, and `attend` and the watch
   view post the same two when you answer; none writes unless you run it that
   way); each lives in `cmd_<name>.go` and registers itself from `init()`.

10. **Never exit because a terminal is small, and leave it as you found it.**
    A pane in a multiplexer (Herdr, tmux) is often half a screen. Every
    full-screen loop draws into the size `termSize` reads (never a made-up
    one), draws `tinyFrame` under 40 by 10 (`tooSmall`), re-measures on
    SIGWINCH (`resizeSignals`, a no-op on Windows: keep the per-OS code in
    `signals_unix.go` / `signals_windows.go`) and once a second, and leaves
    through `altOff`. Contexts that end a view take `stopSignals`, which
    include SIGHUP (closing a pane sends it twice, never SIGTERM): the first
    ends the loop, the restore runs and the exit code is 0; `keepHangup` in
    `main` keeps a second one from killing the process half way. A process
    started with SIGHUP ignored (nohup) leaves it out of both
    (`hangupIgnored`, read before anything subscribes, because subscribing
    turns an ignored signal back on): a long-running command must outlive its
    terminal.
    `--status-file` writes only when its summary changes (`statusWriter`), and
    always through a rename. It is not written until the needs-you list has been
    read (a guessed `needs_you: 0` would say "running" about a plan that waits
    on a person), and the loop's exit writes `stopped` once.
    **A header line never overprints itself.** The top line of the layered
    and mycelium layouts is placed by `chromeRow` (`view_chrome.go`), never
    with fixed offsets: when its parts do not all fit, whole parts are given
    up (the events count, the seq, the word `live`, the brand, the
    dispatcher's words; a stream that is down keeps its word longer) and the
    plan's name is shortened with an ellipsis last, so the name and the
    needs-you count stay down to 40 columns. The tree's and the waterfall's
    first row is written from the left and cut at the edge, so it never
    overprints; it is left as it is, because the tree's note that states were
    worked out here (rule 2) must stay on the row as far as the row reaches.
    A new part of the layered or mycelium header goes through `chromeRow` and
    its tests (`view_chrome_test.go`).

## Credentials

- `GRAPH_API_KEY`: an Enforcer API key. Both viewers accept it.
- `GRAPH_AUTH_HELPER`: `graphwatch` only: a command that prints a JSON object
  of request headers. Pointing it at the `enforcer` Claude Code plugin's header
  helper lets the viewer ride the plugin's OAuth sign-in and refresh on a 401.
- `GRAPH_BASE_URL`: the API origin, then `ENFORCER_BASE_URL`, then the plugin's
  saved `base_url`, default `https://api.instruxi.dev`.
- `ENFORCER_API_KEY` goes only to `ENFORCER_BASE_URL`'s server (else the one in
  use), the plugin's saved sign-in only to the server it was saved for
  (`resolveAuth` in `auth.go`; the plugin's `src/credentials.mjs` has the same
  rules). Never send a credential to another origin: every `http.Client` takes
  `sameOriginRedirect`, because net/http forwards `X-API-Key` across hosts.
- Lite's own key goes out only on connections `lite_key.go` has checked, so
  every request with a credential goes through `client.http`'s transport.

A key or sign-in with only `enforcer:read` is enough to watch. Demo mode also
needs `enforcer:graph-graph-import.write` (graphwatch creates its demo graph
through `POST /graphs/import`) or the graph-nodes, graph-edges and graph-runs
write scopes (graph-live's driver claims, heartbeats and completes runs).

## Conventions

- Keep each viewer self-contained. `graphwatch` imports nothing outside the
  standard library; `graph-live` depends on React, TanStack Query, xyflow and
  the published hooks, nothing else.
- Comments say why, not what. The existing files are the register to match.
- A change to what is drawn gets a golden test or a screenshot in the PR.
- Scenarios live in `demos/graph-live/src/scenarios/<name>.ts` with an id, title,
  one-line description, `build()` and `drive()`. Add one by adding a file and
  registering it in `index.ts`.

## Where the rest is

- The `enforcer` Claude Code plugin, install and sign-in:
  https://github.com/instruxi-io/agent-plugins
- The graph service and the hook packages are private to the organisation. The
  two conventions that matter here: a `requires` edge points from the dependent
  to its prerequisite, and a loop is a set of runs, never an edge.
