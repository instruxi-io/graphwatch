# graphwatch

A command-line client for a plan held in [Enforcer Graph](https://gvnr.io/graphwatch):
a tenant-scoped DAG service where agents claim nodes, do the work, and have each
completion judged against acceptance criteria before anything downstream
unblocks. It draws a graph live in the terminal, lists and queries its nodes,
runs, reviews and memory, and lets a person answer the gates and review items
that need them. Go, standard library only.

```bash
go run . --demo --layout mycelium      # offline: no API, no key
go run . --graph <graph-id>            # watch a real graph
go run . --demo                        # create a demo graph in your workspace and work it
```

## Install

```bash
go install github.com/instruxi-io/graphwatch@latest
```

Or without Go: every version tag publishes a static binary for Linux, macOS and
Windows on amd64 and arm64, with a `SHA256SUMS` file, on the
[releases page](https://github.com/instruxi-io/graphwatch/releases).

```bash
# macOS on Apple silicon; swap the suffix for linux-amd64, linux-arm64, darwin-amd64
curl -fsSLO https://github.com/instruxi-io/graphwatch/releases/latest/download/graphwatch-darwin-arm64
curl -fsSLO https://github.com/instruxi-io/graphwatch/releases/latest/download/SHA256SUMS
grep graphwatch-darwin-arm64 SHA256SUMS | shasum -a 256 -c
chmod +x graphwatch-darwin-arm64 && mv graphwatch-darwin-arm64 /usr/local/bin/graphwatch
graphwatch --demo --layout mycelium
```

On macOS a downloaded binary is quarantined; clear it with
`xattr -d com.apple.quarantine /usr/local/bin/graphwatch` if Gatekeeper refuses it.

Every release binary also carries a signed build provenance attestation, so you
can check it was built from this repository by its release workflow:

```bash
gh attestation verify graphwatch-darwin-arm64 --repo instruxi-io/graphwatch
```

### Platforms

| platform | support |
|---|---|
| Linux, macOS (amd64, arm64) | everything |
| Windows under WSL | everything |
| Windows, native | every table command and `--json`; the watch view draws at a fixed 100x32 and cannot read keys; the picker needs WSL. Use Windows Terminal for colour |

## Enterprise use

- **Network.** graphwatch talks only to the API origin (`--base`, then
  `GRAPH_BASE_URL`, then `ENFORCER_BASE_URL`, then the `enforcer` plugin's
  saved `base_url`, then `https://api.instruxi.dev`), and sends each
  credential only to the server it belongs to (see
  [Server and credentials](#server-and-credentials)). It has no telemetry and
  no update check.
- **Proxies and CAs.** It uses Go's standard HTTP client, so `HTTPS_PROXY`,
  `HTTP_PROXY` and `NO_PROXY` apply, and TLS trusts the system certificate
  store (on Linux, `SSL_CERT_FILE` or `SSL_CERT_DIR` add a corporate CA).
- **Credentials.** Prefer a sign-in through the `enforcer` plugin or
  `GRAPH_AUTH_HELPER` (short-lived OAuth) over a long-lived `GRAPH_API_KEY`;
  the full order is under [Auth](#auth); `graphwatch login` needs nothing installed. A key or sign-in with only
  `enforcer:read` is enough to watch and list.
- **Writes.** Every command is read-only except `decide`, `resolve`, `attend`
  (only when you type an answer), `nodes claim` (one POST to claim that node),
  the watch view (only when you press `a`,
  pick an answer and confirm it with `y`; `--read-only` turns that off) and
  `--demo`. The service still checks each
  write against your role.
- **Supply chain.** One static binary with no dependencies outside the Go
  standard library, built by GitHub Actions with provenance attestations,
  checked by `govulncheck` in CI and before every release.
- **Vulnerabilities.** See [SECURITY.md](./SECURITY.md).

## Herdr desktop app

[`mods/graphwatch`](mods/graphwatch/README.md) is a panel for the Herdr desktop
app: your plans, what needs you, and the answers, through this command.

## Demos

| demo | what it is | needs an account? |
|---|---|---|
| `graphwatch --demo --layout mycelium` | A three-root, depth-four plan worked in-process and drawn as hyphae growing from the roots to the leaves. Nothing leaves your machine. | No |
| `graphwatch --demo` | Creates a `demo` graph in your workspace, grows it and works it with simulated harnesses while you watch. Nothing is archived automatically. | Yes |
| [`demos/graph-live/`](./demos/graph-live) | A browser viewer: the same picture in React, plus scenarios that create a graph and work it the way a set of harnesses would. The minimal reference for `@instruxi-io/graph-hooks`, which is distributed to Instruxi organisation members only. | Yes |

## What it draws

- **auto** (default): the layered picture on a terminal of 80 by 24 or more,
  the tree below that, and it follows the terminal as it is resized (a split
  pane, a window dragged smaller). A layout key (`tab`, `m`, `w`, `t`) picks a
  layout for good; auto stops following the size from then on.
- **layers** (`--layout layers`): prerequisites sit above what they unblock, ordered by a
  Sugiyama barycenter pass. Nodes are dots shaded by `work_state`. Work shows as
  heat: a pulse travels down an edge into a node when its run starts and out
  when it finishes, and everything cools when the plan goes quiet.
- **mycelium** (`--layout mycelium`): a radial view with the roots on an inner
  ring and depth as radius. Hyphae grow from prerequisite to dependent with a
  neighbour-sensing model (steered tips with persistence, attraction to
  targets, negative autotropism via an occupancy field, lateral branches 30 to
  70 degrees off), and fuse on contact. Growth is seeded from node ids and
  cached; a frame only chooses how much to reveal and in what colour.
- **waterfall** (`--layout waterfall`): the plan's timeline the way a browser's
  network panel draws requests. One row per node on a shared time axis: `░`
  queued, `█` work (agent or person), `▒` waiting on a person, `◆` on the
  critical path. Long idle stretches fold to one `┊` column (`l` shows true
  proportions). `w` swaps it with the graph at any time. Beside each bar:
  the row's wall time, then run time, tokens, wait, cost and model as the
  terminal widens.
- **tree** (`--layout tree`): the plan as a git-style graph, one node per
  line, read top to bottom. A node that others wait on owns a rail running
  down to the last of them, and a dependent's line joins every rail it waits
  on, the way a merge commit joins its parents. Nodes that unblock exactly the
  same work share one rail. At most twelve rails are drawn side by side; a
  dependent says how many of its prerequisites are not drawn. Each node
  carries its run time, wait, tokens, cost and model.

Both the waterfall and the tree print the graph's totals under the title (time
run, time waited, tokens, cost), read from `GET /graphs/{id}/stats`. A node
whose runs reported no usage reads `n/r`, never 0, and the totals line says
when it is only a floor.

Rendering is a Braille sub-pixel canvas (2 by 4 dots per cell) under a text
layer. Colours are 24-bit, quantised to 16 levels per channel, and only changed
cells are written each frame.

## What you are looking at

- A **dot** is a node. One function (`stepLook`, `look.go`) decides how it is
  drawn, for every layout and for the plain header's counts, from what the
  server says, in this order: the frontier's `held` list (◫ `held` for a gate
  held by its decision, ▲ `over cap` for a step over its cap, ◈ for one waiting
  on review); then the statuses with a look of their own (◐ running, ◉ failed,
  ● done, ⊘ cancelled, ◈ needs review, ◌ verifying); then the server's
  `work_state` (◇ `decide` for a gate looking for work, ◎ ready, ○ waiting).
  Only when the server sends no `work_state` (Graph Watch Lite up to v0.1.18)
  are ready and waiting worked out here from the prerequisites, and the view
  says so. The layered and mycelium views print `decide`, `held` and `over cap`
  beside the step's name.
- The dispatcher's lease (key `dispatcher-lease`, type `ops`) is bookkeeping,
  not a step: it is not drawn or listed (`nodes` leaves it out of its table and
  its `--json` whatever `--type` says, and `waterfall` drops its row and its
  share of the title row's counts; `waterfall --json` prints the timeline as
  the server sent it). The header says who holds the plan,
  `dispatcher: <host>` while the lease is live, else `no dispatcher`.
- An **edge** points from a dependent to its prerequisite in the API; both viewers
  flip it so work flows downward and outward on screen.
- **Heat** is activity: a pulse travels into a node when a run starts and out when
  it finishes. A quiet plan stops drawing.
- A node is **done** only after its run was judged against the acceptance
  criteria frozen at claim time. A rejected run sends the node back to the
  frontier with its dependents still blocked.

## Flags

| flag | default | meaning |
|---|---|---|
| `--graph` | | graph id to watch |
| `--demo` | false | create a graph, grow it and work it while watching; with `--layout mycelium` an offline demo that needs no API |
| `--size` | 36 | demo: nodes to plan |
| `--workers` | 4 | demo: concurrent harnesses |
| `--fail` | 0.08 | demo: chance a run fails and is retried |
| `--stay` | false | keep watching after the plan completes |
| `--fps` | 15 | frames per second (only changed cells are sent) |
| `--motion` | events | `events`: motion follows graph events and a quiet graph stops drawing; `continuous`: running nodes pulse |
| `--layout` | auto | `auto` (layers at 80 by 24 and up, the tree below that, following the terminal's size), `layers`, `mycelium`, `waterfall` or `tree` |
| `--condense` | 8 | layered view: draw each connected group of at least this many finished nodes as one `◆` node; `0` draws every node (see [condensing](#watch-view-condensing-finished-work)) |
| `--read-only` | false | write nothing: the watch view drops its answer key (`a`) and has no writer; `n` still lists what needs you |
| `--no-bell` | false | do not ring the terminal bell (`\a`) when a new item needs you |
| `--status-file` | | write a small JSON summary of what is drawn to this file whenever it changes (see [Status file](#status-file)) |
| `--no-overlays` | false | plain header: drop the epoch, held and work_state counts, open review count, recruiting demand and stream cursor |
| `--base` | `$GRAPH_BASE_URL`, `$ENFORCER_BASE_URL`, the saved `base_url`, or `https://api.instruxi.dev` | API origin (see [Server and credentials](#server-and-credentials)) |
| `--api-key-file` | | read the API key from this file |
| `--timeout` | 10s | per-request timeout; a request still waiting after 3 s prints `connecting to <host>...` to stderr |
| `--no-color` | false | accepted, but the watch view needs colour: it prints a one-line message and exits 2 (so does `NO_COLOR`) |
| `--json`, `--limit` | | table commands only; the watch view rejects them |

`inbox` also takes two flags of its own, after the graph argument:

| flag | meaning |
|---|---|
| `--watch` | `inbox`: re-read every N seconds (1 or more) and print only changes, `+` for a new item and `-` for one that is gone; cannot be combined with `--json` |
| `--kind` | `inbox`: `review`, `gate` (ready or held by its decision) or `held` (a held step with no review item) lists only that kind; any other value exits 2 |

The watch view draws on a terminal of any size and never exits because one is
small: `auto` draws the tree below 80 by 24, and under 40 by 10, where nothing is
readable, it draws one line (`needs at least 40 by 10`) and goes back to the
picture as soon as the terminal is big enough. With stdout redirected, with
`NO_COLOR` set or with `TERM=dumb` it prints one line to stderr and exits 2
instead of drawing. `graphwatch --version` (or `graphwatch
version`) prints the version; a release build sets it with
`-ldflags "-X main.version=<version>"`, and a plain build prints `dev`. An
unknown first word, such as `graphwatch bogus`, prints the command list and
exits 2.

### Terminal size and signals

The size is read again at once when the terminal sends its window-change
signal (SIGWINCH), and once a second in any case (Windows has no such
signal). Ctrl-C, SIGINT and SIGTERM end the view as `q` does. SIGHUP, which a
terminal sends when it closes and a multiplexer such as Herdr when it closes a
pane or stops (twice, a few tens of milliseconds apart), does the same: the
terminal is put back (main screen, cursor shown, colours and any mouse
reporting reset) and graphwatch exits 0. A second SIGHUP during that is
ignored. A graphwatch started with SIGHUP ignored (`nohup graphwatch tail
<graph> > log &`, or after `trap '' HUP` in a shell) leaves it ignored, in
every command, and keeps running when its terminal closes.

The stream (`GET /graphs/{id}/stream`) reconnects on its own. A `closed` frame
is acted on: `access_revoked` stops the stream (the view keeps polling),
`credential_expired` reads the credential again (a helper refreshes it, an
`--api-key-file` is read again) before reconnecting, and the frame's `retry`
is waited for, up to the back-off's ceiling (15 s). A connection that lasted under five seconds does not reset the
back-off (1 s, doubling to 15 s), so a server that keeps closing at once is
asked less and less often. The header says `live` again on the first frame
after a reconnect.

### Status file

`--status-file <path>` writes one JSON object to `<path>` whenever what the
watch view draws changes, and not otherwise (not every frame, not on a
keepalive). The write is atomic: a temporary file in the same directory,
renamed over the old one, so a reader never sees half a file. Nothing in it is
specific to one reader: a tmux status line can read it as well as a
multiplexer's plugin.

```json
{"graph":"<graph id>","needs_you":4,"running":1,"done":1,"total":8,"state":"needs_you","updated_at":"2026-12-21T10:00:02Z"}
```

- `needs_you` is the length of the needs-you list, the badge's number (`n`
  opens the list).
- `running`, `done` and `total` count steps as the picture draws them; the
  dispatcher's lease is not a step. `done` counts finished steps (done or
  cancelled); a step over its cap or held is not counted as running.
- `state` is the first of these that holds: `offline` (the last read of the
  graph failed), `needs_you` (the list is not empty), `running` (a step is
  running), `done` (every step is finished), else `idle`. When graphwatch
  exits it writes `stopped` once, with the counts it last drew, so a reader can
  tell a viewer that has gone from a plan where nothing moves. (A graphwatch
  that is killed outright, with SIGKILL, cannot.)
- `updated_at` is when the content last changed, in UTC. It does not say the
  viewer is alive: a live viewer on a quiet plan keeps an old one.

The file is first written once the graph and the needs-you list have been read,
so that `needs_you` is a count and not a guess; the one exception is a graph
that cannot be read, which is `offline` at once. It is left in place, as
`stopped`, when graphwatch exits.

## Commands

`graphwatch` with no arguments opens the picker; `graphwatch <command>` runs one
of the commands below. All of them are read-only (GET only) except `decide`, `resolve`, `attend` and `nodes claim`. `decide`, `resolve` and `attend` write only when you answer (one POST per answer); `nodes claim` claims one node with one POST. Global flags:
`--base <url>  --json  --limit <n>  --no-color  --api-key-file <path>  --timeout <duration>`. Flags may come before or after the
positional arguments (`graphwatch nodes --json <graph>` and `graphwatch nodes <graph> --json` are the same).
`graphwatch help <command>` lists a command's flags.
Text that comes from the API (titles, reasons, reports, evidence) is printed with
control characters shown as escapes such as `\x1b`, so a hostile title cannot
move the cursor or clear your screen; `--json` output is untouched.

| command | what it does | worked example |
|---|---|---|
| `graphwatch whoami` | the account, tenant and role the API resolves, and where the credential came from | `graphwatch whoami` |
| `graphwatch graphs` | list the graphs you can see (`--archived` includes archived ones, `--full-ids` prints whole ids), or `graphs show <id\|slug>` for one with its roll-up | `graphwatch graphs` |
| `graphwatch nodes` | list a graph's tasks (`--status`, `--type`; an `ACCESS` column reads the server's `claim_block` and `private`), `nodes show <graph> <key\|id>` with its runs, assignment and private flag, or `nodes claim <graph> <key\|id>` (a write; a node reserved for someone else exits 1) | `graphwatch nodes --status active <graph>` |
| `graphwatch edges` | list a graph's dependencies; `--as-flow` prints prerequisite to dependent | `graphwatch edges --as-flow <graph>` |
| `graphwatch runs` | a node's runs and how they were judged; `runs show <graph> <node> <run>` (node by key or id, run by id or unique prefix; `--full` prints evidence in full) | `graphwatch runs <graph> <node>` |
| `graphwatch review` | human review items holding a graph (`--open`, `--all`), then the gates awaiting a decision; `review show <graph> <item>` | `graphwatch review <graph>` |
| `graphwatch decide` | record an arbitrator's decision on a gate node, named by key, id, or the start of its id as `inbox` shows it (`--note`, `--follow-up`, repeatable); prints the node's new status and the steps the decision released (those not claimable before it, by the `work_state` of the nodes read to find the gate: `nothing new is ready to claim` when there are none; when the nodes carry no `work_state`, the server's whole list under `ready to claim now (N):`; `--json` is the server's answer as it came) | `graphwatch decide <graph> ship-gate ship --note "smoke passed"` |
| `graphwatch inbox` | one numbered list of what needs a person (see [What needs you](#what-needs-you)), each with the actions that answer it; prints `nothing needs you` when empty | `graphwatch inbox <graph> [--watch secs] [--kind review|gate|held]` |
| `graphwatch resolve` | answer a review item with any action the service takes for its kind: `approve`, `reject`, `rejudge`, `accept`, `override`, `keep`, `merge`, `discard`, `keep_a`/`keep_b`/`keep_both`, `dismiss`, `retry`, `reply`, `fail`. Flags: `--note` (required for override), `--into` (merge target), `--text` (reply), `--profile` (approve an undecided route, the hosted service's), `--max-turns` and `--max-usd` (continue on a step over its cap: the raised cap, one at least; whole turns of 1 or more, dollars above 0), `--token-budget` (continue on a graph over its token budget, Graph Watch Lite's: the new budget, above the tokens used). `continue` on an over-cap or over-budget item without its raised limit, or on an over-cap item with a figure that is not above the cap in force, is refused here before anything is sent (see [Over a cap](#over-a-cap)). A row that lists its own actions is the service's answer to what resolves it now: a word it does not list is refused here, and a row that lists none is refused for any word, with a sentence saying nothing resolves it now and that it is answered in the app (exit 2; nothing is sent; `merge --into <id>` is the one word left to the service, which takes it on an observation whose row leaves merge out). A row with no actions field is left to the service, which prints its 400 and the item's kind for a wrong word. `inbox` and `attend` list each item's actions. `<item>` is the id `inbox` shows, a unique prefix of it (4 characters or more, with or without the kind in front), or the whole id; a prefix that fits several lists them and sends nothing. Prints the node's new status and its dependents. Needs arbitrator rights | `graphwatch resolve <graph> run:3f9a rejudge`, `graphwatch resolve <graph> obs:12 merge --into obs:7`, `graphwatch resolve <graph> node_over_cap:01a2... continue --max-turns 120` |
| `graphwatch attend` | follow a graph and answer what needs you inline (see Attended mode); `--poll` sets the re-read interval in seconds, default 15 | `graphwatch attend <graph>` |
| `graphwatch epochs` | replay history; `epochs show <graph> <epoch>` | `graphwatch epochs <graph>` |
| `graphwatch access` | who can reach a graph (`--full-ids`) | `graphwatch access <graph>` |
| `graphwatch recruiting` | what one graph recruits for | `graphwatch recruiting <graph>` |
| `graphwatch work` | the work lobby: graphs looking for workers or validation (`--state`, `--kind`, `--tier`, `--for`, `--graph`, `--watch`, seconds between polls, minimum 5) | `graphwatch work --kind work` |
| `graphwatch query` | query nodes or runs across every graph you can see; `--all` follows `next` | `graphwatch query nodes --all` |
| `graphwatch recall` | search a graph's memory (its observations): `--q` text, `--node` key or id, `--file` path, `--kind`, `--since` (a positive window such as `30m`, `2h` or `3d`, applied to created_at; zero or negative exits 2; not applied with `--json`), `--sort` (`rank` or `time`; rank keeps the server's order, time is newest first; not applied with `--json`). `--since` and `--sort time` read the result set 50 hits a page, up to 500 hits, then filter, sort and cut to `--limit`; if the 500 bound is reached a note on stderr says so, and the global `--limit` (at most 50 for recall, otherwise exit 2); prints kind, node, created_at, run id and the first line of each body, `--json` for the raw payload | `graphwatch recall --q sqlite --limit 5 <graph>` |
| `graphwatch context` | a graph's context pack: sha256, size, build time and whether recall is enabled | `graphwatch context <graph>` |
| `graphwatch tail` | follow a graph's event stream as text; `--cursor` resumes from a cursor, `--save-cursor` resumes next run | `graphwatch tail --save-cursor <graph>` |
| `graphwatch tree` | a graph as a git-style tree, printed once: one node per line with branch and merge rails; `--cols` sets the columns | `graphwatch tree <graph>` |
| `graphwatch waterfall` | a graph's timeline as a waterfall, like a browser's network panel: one row per node on a shared time axis, `░` queued, `█` work (agent or person), `▒` waiting on a person, `◆` on the critical path; long idle stretches fold to one `┊` column unless `--linear`; `--follow` keeps it live, re-reading every `--interval` seconds (default 5); `--width` sets the columns when printing once; `--json` prints the service's timeline | `graphwatch waterfall --follow <graph>` |
| `graphwatch snapshot` | a graph as the layered view draws it on opening, for a program that draws it itself: each step's state, layer and place, the edges, counts and what needs you (see [Snapshot](#snapshot)); `--condense` folds finished groups of at least that many steps (default 8, `0` keeps every step), `--open` keeps the steps or groups named (ids, comma separated) unfolded, `--epoch` draws an earlier epoch from its runs; takes no `--limit` | `graphwatch snapshot <graph> --json` |
| `graphwatch help` | list commands, or describe one | `graphwatch help runs` |

Output below is copied from a real run against a local fake API (ids shortened,
no credentials). Real output depends on your graph.

```text
$ graphwatch graphs
ID        SLUG   NAME        MODE  LIFECYCLE
11111111  alpha  Alpha plan  dag   open

$ graphwatch nodes <graph>
KEY     TYPE  STATUS  WORK_STATE        TIER  ACCESS  TITLE
design  task  done    finished          -     -       Design
build   task  active  looking_for_work  -     -       Build

$ graphwatch nodes --status active <graph>
KEY    TYPE  STATUS  WORK_STATE        TIER  ACCESS  TITLE
build  task  active  looking_for_work  -     -       Build

$ graphwatch edges <graph>
FROM_KEY  RELATION    TO_KEY  TYPE
build     depends on  design  requires

$ graphwatch edges --as-flow <graph>
PREREQUISITE  ->  DEPENDENT  TYPE
design        ->  build      requires
```

The `requires` edge points from the dependent to its prerequisite; `edges`
labels it "depends on", and `--as-flow` flips it for reading.

`runs`, `review`, `epochs`, `access`, `recruiting`, `work`, `query` and `tail`
follow the same pattern: `graphwatch help <command>` gives the exact flags, and
each prints a table and accepts `--json`.

### `query` flags

Each filter is sent to the server as the query parameter of the same name
(dashes for underscores); the server rejects one it does not know for that
kind. `graphwatch help query` gives each flag's meaning.

| flag | filters |
|---|---|
| `--graph-id` | only this graph (id) |
| `--status` | node or run status, e.g. active or done |
| `--type` | node type |
| `--key` | node key (exact match) |
| `--q` | free-text search over node titles and keys |
| `--epoch` | only this epoch number |
| `--assignee` | nodes assigned to this account |
| `--assignee-group` | nodes assigned to this group |
| `--claimer` | runs claimed by this account |
| `--runner` | runs recorded under this runner label |
| `--verdict` | runs with this verification verdict (e.g. verified, rejected) |
| `--waiting` | nodes waiting on this condition (e.g. judges or a human) |
| `--link-system` | nodes linked to this external system |
| `--link-role` | nodes whose link has this role |
| `--has-output` | nodes that declare or hold this output name |
| `--from` | only rows at or after this time (RFC 3339) |
| `--to` | only rows before this time (RFC 3339) |
| `--time-field` | which timestamp --from and --to apply to |
| `--include-archived` | true to include archived graphs |
| `--work-state` | the server's work_state, e.g. looking_for_work |
| `--sort` | sort field, with a leading minus for descending |
| `--group-by` | group rows by this field and print counts instead of rows |
| `--agg` | aggregate to compute per group, e.g. count or avg:field |
| `--tz` | time zone for time bucketing, e.g. UTC |
| `--offset` | skip this many rows (grouped results page by offset) |
| `--after` | resume after this page cursor |
| `--node-id` | runs of this node (id) |
| `--node-key` | runs of the node with this key |
| `--node-type` | runs of nodes of this type |
| `--attempt` | runs with this attempt number |
| `--verdict-resolution` | how the verdict was resolved, e.g. judge, vote or human |
| `--min-duration-seconds` | runs that took at least this many seconds |
| `--max-duration-seconds` | runs that took at most this many seconds |
| `--has-evidence` | true for runs that carry evidence |
| `--where` | predicate `path:op:value`, repeatable and ANDed |
| `--all` | follow the next-page cursor until exhausted, bounded by `--limit` (default 200) |

### `--json` piping

`--json` prints the API's data payload, so it pipes into `jq`:

```bash
graphwatch nodes --json <graph> | jq -r '.[].key'
graphwatch nodes --json <graph> | jq '[.[] | select(.work_state == "looking_for_work")] | length'
graphwatch graphs --json | jq -r '.[].slug'
```

```text
$ graphwatch nodes --json <graph> | jq -r '.[].key'
design
build
```

## Snapshot

`graphwatch snapshot <graph> --json` prints one object. State, layer, order and
folding come from the layered view's own code.

```json
{
  "graph": {"id": "…", "title": "…"},
  "epoch": 1,
  "counts": {"done": 1, "running": 0, "ready": 1, "waiting": 0, "failed": 0, "review": 0, "decide": 0, "held": 0, "over_cap": 0},
  "needs_you": [],
  "nodes": [
    {"id": "a", "key": "design", "title": "Design it", "kind": "task", "state": "done", "layer": 0, "order": 0, "folded": null},
    {"id": "b", "key": "build", "title": "Build it", "kind": "task", "state": "ready", "layer": 1, "order": 0, "folded": null}
  ],
  "edges": [{"from": "a", "to": "b"}]
}
```

- `state` is `done`, `running`, `ready`, `waiting`, `failed`, `review`,
  `decide`, `held`, `over_cap`, `verifying` or `cancelled`. `counts` counts
  steps by state, every step of a folded group included; `verifying` and
  `cancelled` appear there only when a step is in them.
- `layer` 0 is the top, `order` is left to right within a layer, both from 0.
  A loop can leave the watch view's top row empty; a snapshot does not count it.
  An edge goes `from` the prerequisite `to` the step that needs it.
- Only finished steps with nothing unfinished anywhere behind them fold, as in
  the watch view.
- A folded group is one node: its `id` is `group:` and its first member's id,
  its `key` and `title` are the view's label (`×9 build`), its `state` is
  `done`, and `folded` holds `count` and the `members`' ids, which are not
  listed as nodes. Edges name the group.
- `key` is the view's label, and what a `needs_you` entry's `node` names. A
  node with no title has its key as `title`.
- `needs_you` is the list `inbox --json` prints.
- `kind` is `gate` for a gate and `task` for every other step. The
  dispatcher's lease is not a step and is left out.
- `epoch` is the one drawn and `current_epoch` the plan's; both are 0 when the
  server serves no epochs. `epochs` is the list, newest first, as
  `epochs --json` prints it.
- `--epoch n` for an earlier epoch sets `history`. No server keeps a past
  epoch's plan or its questions, only its runs. So it shows the steps the plan
  has now (those added after that epoch ended are left out), each as its last
  run of the epoch left it: `done`, `failed`, `cancelled` or `not_run`.
  `needs_you` is empty, and `timeline` holds those runs in the shape of
  `waterfall --json`, without queued and waiting stretches.
- The graph, the needs-you list, the nodes and the edges are separate reads, so
  a plan that moves between them can show one step ahead of another.
- A watch view can order the steps within a layer differently from a snapshot:
  one that was open while the plan grew keeps its nodes' places, and one that
  loaded a plan of more than 200 nodes placed them as the pages arrived.

## What needs you

`inbox`, `attend`, the gate block of `review` and the watch view's badge,
panel and header all read one list, and the number shown anywhere is its
length. It is what the server says needs a person:

1. every open review item, with the actions its row lists (Graph Watch Lite
   lists the ones that resolve it now). **One rule for the list**: a row whose
   `actions` field is there and empty (or only blank words) means nothing
   resolves it as it stands, so graphwatch offers no command for it, counts it,
   and `resolve` refuses it ("nothing resolves ... look at it in the app");
   a row with no `actions` field at all (an older server, or the hosted queue
   before it lists them) gets its kind's actions from graphwatch's table,
   which is checked against the shared spec (`testdata/dagspec`, copied by
   `scripts/sync-dagspec.sh`). `null` reads as no field. `inbox --json` keeps
   the difference: `"actions": []` is nothing now, no `actions` key is a kind
   graphwatch does not know;
2. every gate on the frontier (`GET /graphs/{id}/frontier`), answered with
   `decide` and the gate's options;
3. every gate in the frontier's `held` list with reason `gate_held`: a gate
   held by its decision, decided again the same way;
4. any other `held` entry (`needs_review`, `over_cap`) with no open review
   item, shown as held with no action: answer it in the app.

A review item of a kind graphwatch does not know, with no actions field on its
row, offers nothing ("answer this one in the app, or update graphwatch"): a
guessed approve or reject would only be refused.

**Ids.** `inbox`, `review` and the watch view's panel show an id as
the shortest prefix that is unique among the rows listed (rows `--limit` cuts
count too), and never fewer than 8 characters, so it can be pasted into
`resolve`, `review show` or `decide`
(the other tables keep their 8 characters, and `--full-ids` where they have it).
Graph Watch Lite makes ids in time order, so the first 8 characters of
everything made in the same minute are the same, and its review item ids start
with the item's kind
(`node_over_cap:<run id>`); while the kind has its own column, the kind is
left off the id. `resolve` takes that shortened id, a longer prefix (4
characters or more, with or without the kind), or the whole id. A prefix that
fits several items prints them whole and sends nothing; one that fits an open
item and a resolved one means the open one. `decide` reads a gate the same
way: a start that fits several gates means the one that needs a decision (a
gate ready to decide, or held by its decision), so the id `inbox` shows works
while the graph's other gates, done or not ready yet, share its first
characters.

### Over a cap

A step over its cap (`node_over_cap`, both servers) and, on Graph Watch Lite, an
epoch over the graph's token budget (`graph_over_budget`) wait for a person.
`continue` raises the limit and lets the work go on; both servers refuse it
without a raised limit in the request, so the answer carries one:

```bash
graphwatch resolve <graph> <item> continue --max-turns 120      # or --max-usd 10, or both
graphwatch resolve <graph> <item> split --note "too big"        # stop the step; needs no limit
graphwatch resolve <graph> <item> continue --token-budget 500000  # a graph over its token budget
```

This is the command `enforcer dispatch status` prints for such an item. With
no usable limit, `continue` is refused here and nothing is sent:
`continue needs a raised cap: max_turns (>= 1) and/or max_usd (> 0)` (the
server's own sentence; for a budget, `continue needs a token_budget above the N
tokens this epoch has used`, when the row says N). A figure that does not take the step out of
being over its cap is refused too, because both servers take any positive cap
and the step would go over again at its next heartbeat. Three things are
refused, each with what to go above: a figure not above the cap in force (the
row's `caps` are the graph's, so the cap a person raised it to is read from the
row's reason, `max_turns 3 exceeded: 5 turns`), `max_turns 1 is not above the
cap in force (1); the run used 2 turns. Give a cap above 2, or split to stop the
step.`; a figure below what the run used (`max_turns 3 is below what the run
used (5 turns).`); and the figure the reason names left out (`max_usd was not
given, and it is the cap the step is over ($2.00; the run used $2.50).`), since a
raise applies figure by figure. A figure the row gives nothing to hold it
against is left to the server. A limit flag on any other
action is a usage error (exit 2). `inbox --json` carries the row's current cap
and usage as `cap`, and `review show` prints it as `limit:`.

`attend` and the watch view show that line first (`cap max_turns 1; used 2
turns`) and then ask for the new limit: `120` raises the turn cap, `$10` the
dollar cap, `120 $10` both (`turns=120` and `usd=10` also work), and a
graph over budget takes the new token budget; whatever follows is the note.
An undecided route (`route_undecided`, the hosted service's) asks for the
profile on approve: `attend` takes `<n> approve profile=<id> [note...]`, the
watch view asks for it in its text step.

A server that does not serve the frontier, sends no `held` list (an empty
list is an answer; a missing one is an older server), or refuses a graph that
is not a dag (mode `graph`: `409 graph_not_acyclic`, which both servers
answer), gets the list worked out locally: open review items plus the gates
whose status is active, failed or needs_review and whose prerequisites, by the
graph's `dependency_edge_type`, are all done. The listing then says "worked out
locally", and a gate held by its decision cannot be seen.

## Attended mode

`graphwatch attend <graph>` prints the inbox (the same listing as `inbox`),
then follows the graph's event stream and prints each new item as it appears,
with a terminal bell (`\a`) and a status line such as `2 need you`. Any stream
event (not a keepalive) triggers a re-read. If the stream is refused or drops,
it re-reads every `--poll` seconds (default 15) instead.

Input is one line at a time on stdin, so it needs no terminal mode and works the
same on every platform:

```
<n> approve|reject|override [note...]   answer review item n (override needs a note)
<n> continue <cap> [note...]            a step over its cap: 120, $10 or 120 $10; a graph over budget: the new token budget
<n> approve profile=<id> [note...]      an undecided route (the hosted service's)
<n> decide <decision> [note...]         decide gate n
list    help    quit
```

Item numbers are fixed when an item first appears and are not reused. If a gate
lists `options`, a decision outside them is refused before anything is sent. An
answer is sent under your own credential, so the service still decides whether
you may: a 403 prints `you are not an arbitrator on this graph`. At end of
input `attend` exits 0, so it can be piped.

## Interactive picker

`graphwatch` with no arguments lists your graphs.

| key | action |
|---|---|
| `up` / `k`, `down` / `j` | move the cursor |
| `/` | filter the list (Esc clears the filter) |
| `enter` | watch the graph (layers) |
| `m` | watch the graph as mycelium |
| `w` | watch the graph as a waterfall |
| `T` | watch the graph as a tree |
| `t` | tail the graph's events |
| `r` | refresh the list |
| `q` / `esc` | quit |

## Watch view: inspector and header

In the watch view the arrow keys (or `h j k l`) move a selection to the nearest
node, `enter` opens the inspector (who the node is assigned to, its latest run,
evidence, verdicts, tier and route) and `esc` closes it. The assignee is shown
by name (an agent's or person's username, read from the graph's member list),
the group when there is one, and whether the assignment is advisory or
reserved; a node nobody owns says `unassigned`. `graphwatch nodes show` names
the assignee the same way. With no member list to read, the account id shows
(eight characters in the inspector). While it is open, moving the selection
shows the next node, and an event for that node refetches it.

When the graph is bigger than the terminal, the view follows the busiest layer
and the rest is clipped at the header and the event ticker. To look around:

| key | does |
|---|---|
| `0` | fit the whole graph on screen (labels drop out when rows get tight) |
| `Ctrl`+arrows | pan |
| `Shift`+`↑`/`↓` (or `+`/`-`) | zoom in / out |
| `Shift`+`←`/`→` | narrower / wider layers |
| `PgDn`/`space`, `PgUp` | page through the layers |
| `G`/`End`, `g`/`Home` | bottom / top |
| `f` | back to following the work at the default zoom |
| `esc`, `b`, `backspace` | back to the list of graphs (also from `--graph <id>`) |
| `q` | quit (back to the list when the view was opened from it) |

Moving the selection off the edge scrolls (and, zoomed in, pans) with it, so the
mouse wheel works too: terminals send it as arrow keys on the alternate screen.
`Esc` closes an open inspector first. The `--mycelium` view always fits the
screen and ignores the scroll, pan and zoom keys.

## Watch view: condensing finished work

A big plan is mostly finished work. In the layered view, finished nodes (done
or cancelled) that depend on one another form a group, but only those with
nothing unfinished anywhere behind them, so folding never draws a loop the plan
does not have. A group of at least
`--condense` nodes (default 8) is drawn as one `◆` node, labelled with its
size and its members' most common key prefix, or the top two when no one
prefix covers half (`×94 xeni·travel`). It keeps its members' edges to the rest
of the graph. The header still counts every node.

| key | does |
|---|---|
| `enter` on a `◆` | open the group: its nodes fan out of it and the selection moves to its first |
| `x` | fold the selected node's open group back into one `◆` |
| `X` | fold every group you opened, wherever the selection is |
| `tab` | switch layout in place: layers, then mycelium, then waterfall, then tree, then layers again |
| `t` | tree layout (git-style rails); `t` or esc returns to the graph |
| `m` | mycelium layout; `m` again returns to layers |
| `w` | waterfall (the plan's timeline); `w` or esc returns to the graph |
| `c` | condensing off (every node drawn) or back on (every open group folds) |

Going to a node inside a group (from the needs-you panel, say) opens that
group. A node that finishes joins its group on the next read. The mycelium
view never condenses.

The header shows the epoch, how many steps are held (the length of the
frontier's `held` list; left out when the server sends none), the work_state
counts the server sent (a zero is left out), how many review items are open,
recruiting demand and the stream cursor. `--no-overlays` drops it back to a
plain header.

On a graph with a loop the epoch segment reads `epoch 3 of 20 · 2 completed`:
the epoch it is on, how many the loop is scheduled for (its `max_epochs`) and
how many have run to the end. A loop with no cap reads `epoch 3 · 2 completed ·
looping, no cap`. An epoch counts as completed when every node in it was done
or the loop itself started the next one; an epoch ended by a manual reset does
not count, and the current epoch counts once the graph has nothing left to do
(its cooldown, or the last one scheduled).

## Watch view: what needs you

The top line carries a `needs you: N` badge, read from the same list as
`graphwatch inbox` and `attend` ([What needs you](#what-needs-you)) and re-read
on stream events, at most once a second, and on the poll. The first read is
the baseline and rings nothing; after that each item that is new to the
session rings the terminal bell once, and a refresh that finds the same items
rings nothing. `--no-bell` silences it.

| key | action |
|---|---|
| `n` | open or close the needs-you panel |
| `up` / `k`, `down` / `j` | in the panel: move the cursor |
| `enter` | in the panel: move the graph selection to the item's node |
| `a` | answer the item under the panel cursor, or the item on the selected node |
| `1`-`9`, arrows, `enter` | choose a gate's decision (its `options`, else approve/reject) or a review item's action (the ones `inbox` and `attend` show); an item with none says to answer it in the app |
| text, `backspace`, `enter` | the note (optional; required for `override`), the merge target / reply text, the raised cap for `continue` on an over-cap step or the new token budget on an over-budget graph (`120`, `$10`, `120 $10`; the current cap and usage are shown above it), or the profile id for `approve` on an undecided route |
| `y` | on the confirm screen: send it. Any other key cancels and writes nothing |
| `esc` | cancel the answer, or close the panel |

The confirm screen shows the graph, the gate or item, the decision or action
and the note exactly as they will be sent. `y` sends through the same calls as
`attend` (`decide` and `resolve`), prints the service's answer (or refusal) on
the status line and re-reads. `--read-only` removes `a` and the writer, so the
watch view issues only GETs and the stream. Ctrl-C leaves from any step with
the terminal restored.

## Auth

### Sign in

```bash
graphwatch login                 # opens the browser; watch, list and answer
graphwatch login --read-only     # enforcer:read only: watch and list, never answer
graphwatch login --no-browser    # over SSH: prints the address to open elsewhere
graphwatch logout                # revokes the sign-in on the server and forgets it
```

`login` is a standard OAuth 2.1 browser sign-in (authorization code + PKCE,
loopback redirect on 127.0.0.1). It needs no plugin and no API key. The
access token refreshes itself until the server's refresh lifetime runs out;
then run `graphwatch login` again. Over SSH, sign in in any browser and paste
the address it ends on (`http://127.0.0.1:…/callback?code=…`, even if that
page does not load) back into the terminal.

The sign-in is kept in `~/.config/graphwatch/credentials.json`
(`~/Library/Application Support/graphwatch` on macOS; `$GRAPHWATCH_CONFIG_DIR`
overrides), mode 0600, with one session per API origin, so dev, UAT and prod
can all be signed in at once. `--base` picks which one `login` and `logout` act on.
Several graphwatch processes share it safely: a refresh happens under a lock,
because each refresh token works once.

### Resolution order

Every command and the watch view use one resolution order, from `auth.go`. The
first source that is set wins:

1. `--api-key-file <path>`: the key is read from that file
2. `GRAPH_AUTH_HELPER`: a command that prints a JSON object of request headers; run again on a 401
3. `GRAPH_API_KEY`
4. `ENFORCER_API_KEY`, when it belongs to the server in use
5. `graphwatch login`, for the API origin in use
6. the `enforcer` Claude Code plugin's sign-in, through its header helper, when it was saved for the server in use
7. `enforcer.api_key` in `~/.enforcer/credentials.json`, likewise

### Server and credentials

graphwatch talks to one server, the first of:

1. `--base <url>`
2. `GRAPH_BASE_URL`
3. `ENFORCER_BASE_URL`, the variable the `enforcer` plugin and its dispatcher use
4. the `base_url` the plugin's sign-in saved in `~/.enforcer/credentials.json`
   (any `https` origin, or `http` on the loopback)
5. `https://api.instruxi.dev`

`GRAPH_BASE_URL` comes first because it is the narrower setting: it names the
graph API's server only, where `ENFORCER_BASE_URL` names the server of every
Enforcer tool in the shell. The plugin orders them the same way, and its
dispatcher sets both to one server when it prints a graphwatch command.

A credential is sent only to the server it belongs to, by the same rules the
plugin follows, so a shell set up for a local Graph Watch Lite app never sends
the app's key to the hosted service, and the hosted sign-in on the same
machine never reaches the app:

- `ENFORCER_API_KEY` belongs to `ENFORCER_BASE_URL`'s server when that is set,
  else to the server in use.
- The plugin's saved sign-in (its header helper, and `enforcer.api_key`)
  belongs to the server it was saved for: its `base_url`, else its token
  endpoint's origin, else `https://api.instruxi.dev`. A `GRAPH_AUTH_HELPER`
  that runs the plugin's `enforcer-headers.mjs` is that sign-in, and is
  bound the same way.
- `graphwatch login` keeps one session per server.
- `GRAPH_API_KEY`, any other `GRAPH_AUTH_HELPER` and `--api-key-file` name no
  server and are sent to the one in use, except that when `ENFORCER_BASE_URL`
  names another server than the saved sign-in's and `ENFORCER_API_KEY` is set,
  that key wins over `GRAPH_API_KEY` and `GRAPH_AUTH_HELPER` (which are then
  most likely the usual server's).
- Graph Watch Lite's own key (`--api-key-file` naming the `token` file in its
  data directory) with a loopback server is sent only to the Lite that wrote
  the `run.json` beside it, checked on every connection before the key is
  sent, so a program that takes the port after Lite stops does not get it. A
  Lite that comes back on the same port is found again.
  - On Linux the kernel is asked who holds the port, before and after
    connecting: it must be the process `run.json` names, run by the key's
    owner.
  - On macOS and Windows that cannot be asked. The process must be alive and
    the port must answer with `run.json`'s instance id, which is not secret:
    while that process lives without its port (as it shuts down), or after a
    crash when another process has its number, another user's program that
    repeats the id would be sent the key.
  - A copy of the key under another name or directory, or the key in
    `GRAPH_API_KEY` or `ENFORCER_API_KEY`, is not recognised as Lite's and is
    not checked.
- A header helper runs with `ENFORCER_BASE_URL` set to the server in use, and
  without an `ENFORCER_API_KEY` that belongs to another server.

When every credential found belongs to another server, graphwatch calls the
server unauthenticated and says so on stderr, naming what it kept back and
for which server. `graphwatch whoami` shows the server, which setting chose
it, the credential, and each credential not sent (`not_sent` in `--json`).

graphwatch never refreshes the plugin's OAuth session itself: the plugin's
helper rotates a single-use refresh token and writes it back, so refreshing
it here, or writing `~/.enforcer/credentials.json`, would sign the plugin out.
`graphwatch login` keeps a separate session for that reason. No command prints
a key, token or Authorization header.

`graphwatch whoami` shows which source won:

```text
$ graphwatch whoami
FIELD       VALUE
base url     http://127.0.0.1:8765
server from  GRAPH_BASE_URL
credential   GRAPH_API_KEY
account      dev@example.com
tenant       Example Workspace
role         admin
```

The live `--demo` creates its graph through `POST /graphs/import`, so a sign-in
holding `enforcer:graph-graph-import.write` is enough; it does not need
`graph-graphs.write`.

## Tests

`go test ./...` runs unit tests and golden tests. The golden files are plain
text under `testdata/` and are compared in full; a failure prints the
first differing lines.

- `layers_frames.txt`: four frames (the first, the two around a status change,
  and the last of 90) of the layered layout.
- `mycelium_mid.txt`, `mycelium_settled.txt`: the fixed demo plan at 100x36,
  mid-growth and settled, with the travelling particles removed because their
  speeds vary from run to run. Growth itself uses no clock and no randomness.

A changed golden means a changed drawing. If that is intended, regenerate on
purpose and review the diff:

    go test ./... -run GoldenPinned -update

## Licence and scope

graphwatch and the demos in this repository are MIT licensed (see
[LICENSE](./LICENSE)). The Enforcer Graph service and its API are not part of
this licence and are not open source; using graphwatch against a real plan
requires an Enforcer account. See [AGENTS.md](./AGENTS.md) before changing
anything.
