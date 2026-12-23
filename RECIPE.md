# Graph Watch

The graphwatch mod: a window onto plans that are graphs of steps. A panel lists your plans in their
folders, shows what in each one waits on you and lets you answer it. **Open**
draws a plan in a tab of its own, five ways, with a mark and colour for each
step's state.

![Graph Watch](preview.png)

The picture shows made-up plans: a plan's graph tab on the left, the panel split
beside it on the right.

## Before you add it

**This mod is only useful if you already have a Graph Watch server.** It holds
no plans of its own and there is no demo:

- **Graph Watch Lite**, the local server it works best with, has **no public
  download**.
- **Hosted** needs an account and `graphwatch login`. Only reading has been
  tried there: the plan list, what needs you, plan and step details, the five
  views and earlier epochs. Answering, **Terminal view**, plan folders and a
  server you add yourself have not been tried.
- `graphwatch --demo` draws a demo in the terminal. It does not feed this mod.

With nothing else installed the panel only says what is missing.

**It runs programs**: `sh`, `env`, `graphwatch`, `gwlite`, `enforcer`, `hc`, and
`gsettings` or `defaults` (to learn whether you turned animations off).

**It reads files outside its folder**: Lite's `run.json`, and the version in the
dispatcher's `package.json`; on Linux it also reads `/proc` to check that Lite's
process holds its port. It hands key files to other programs by path and does
not read them itself.

**Network**: the mod makes one request of its own, to Lite's health address on
`127.0.0.1`. `graphwatch` talks to whichever server you chose.

**It can spend money.** **Run…** starts real model workers, which **cost money**,
run commands and change files, and may push branches and
open pull requests. **Draft plan** and **Send changes** call the model connected
in Lite, which may cost money too. Each needs a click; Run asks again first.

**You need**

- The Herdr app (tried with 0.1.21, on Linux). Linux or macOS; macOS is untried.
- [`graphwatch`](https://github.com/instruxi-io/graphwatch/releases) v0.19.0 or
  newer (tried with v0.29.0 only).
- A server: Graph Watch Lite on this computer, or a hosted or own endpoint.
- For **Run** only: Lite, and the `enforcer` dispatcher 1.15.3 or newer from
  [instruxi-io/agent-plugins](https://github.com/instruxi-io/agent-plugins).

## What you see

**The panel** is a 1100 × 720 dialog, or a pane, in your theme's colours, 12px.

- **Header**: `Graph Watch`, the endpoint as a small menu (`● Lite ▾`), how many
  items need you (`2 need you`), and `✕` in the dialog.
- A line or two under it only when something is wrong or the menu is open.
- **Left column, 300px**: `Filter graphs`, `+ New` (Lite only), then folders with
  `▾`/`▸`, the count that need you and the number of plans, and the plans.
- **Right**: the chosen plan's folder and name, `Open`, `Terminal view`, a
  progress bar, step counts, a card for each thing that needs you, then the
  steps (up to 80 listed). Pinned at the bottom: `New epoch…` and `Run…`.
- Under 720px wide it is one column, with `← Plans` to go back.

**The graph tab**, named `graph: <folder>/<plan>`. Its header has the plan's
name, `epoch N`, `New epoch…`, `Run…` or `Stop after this step`, a switch between five views,
the step counts, `needs you: N`, and zoom in Layers and Branch.

| View | What it draws |
| --- | --- |
| Layers | two-line cards (key, state, title) with a stripe in the state's colour, prerequisites above, curved links |
| Branch | a line a step with coloured rails like `git log --graph`; in a wide pane also its title, what it comes after, and its state |
| Waterfall | a bar a step: queued, agent run, person's run, waiting, failed; idle time is folded |
| Mycelium | the whole plan in rings around the first steps, each step near the one it follows, names where they fit; always fitted to the pane |
| Activity | runs starting and ending, newest first; in a wide pane also the step's title and state |

| State | Mark | Colour |
| --- | --- | --- |
| done | ● | `#40c4a0` |
| running | ◐ | `#fcba1e` |
| ready | ◎ | `#c8cede` |
| waiting | ○ | `#5c6276` |
| failed | ◉ | `#eb4034` |
| review | ◈ | `#fabe3c` |
| decide | ◇ | `#fabe3c` |
| held | ◫ | `#f58246` |
| over cap | ▲ | `#f56e5a` |
| verifying | ◌ | `#aa8cfa` |
| cancelled | ⊘ | `#5a5c68` |
| not run | ○ | `#5c6276` |
| folded run of done steps | ◆ | as done |

Links: into running work `#fcba1e` 2px; settled `#28645a` dotted; released
`#787e96` dashed; idle `#4a4d64`. Light themes use darker colours.

## How it behaves

It does not follow Herdr's agent statuses (working, blocked, done, idle) and
publishes none. What it shows is each step's state, above.

- **Open it** from the command palette: **Graph Watch** (dialog) or
  **Graph Watch: open beside** (pane).
- It reads again about every 3 seconds, only while it can be seen.
- **Keys in the panel**: ↑ ↓ move, → ← open and close folders, Enter opens the
  plan's tab, `/` filters, Esc closes the dialog. In a graph tab the arrows move
  between steps, Enter opens a folded group, `x` folds it, Esc closes details.
  No key starts a run or answers anything.
- Click a step for its details. In the panel that is its description,
  acceptance, proof and history.
- **Answering** asks first, in a dialog naming the answer and step. `Confirm` is
  ignored for half a second. Nothing is sent after a failed read.
- **Show in plan** on a needs-you card opens the tab with that step selected.
- **Terminal view** runs `graphwatch --graph <id>` in a terminal.
- **What moves**: a step whose state changes is ringed briefly, new Activity
  lines slide in, dialogs rise into place, the progress bar eases. A running
  step's ◐ mark turns over a still glow, about four times a second (under twice on a plan of
  more than 50 steps). Nothing else
  repeats, and with animations off in GNOME (or Reduce motion on macOS) nothing
  moves.
- **+ New** (Lite): describe a plan and Lite's planner drafts it for you to
  accept, or import a JSON plan document. Neither runs it.
- **Run…** (Lite only) asks for 1–3 workers and a folder of repo checkouts (no default), states the
  cost, and starts `enforcer dispatch`. **Stop after this step** (for
  dispatchers on this Lite only) starts no new workers; running ones finish their
  step, and the mod says so until the dispatcher exits.
- **New epoch…** (Lite only) shows what would be reset, then runs the plan's
  steps again, keeping earlier runs as history. Earlier epochs are read-only.
- **Start Lite** appears when `gwlite` is installed but not running.

## Built from

One mod, `mods/graphwatch/`: `"place": "none"`, `"title": "Graph Watch"`,
`"overlay": {"kind": "dialog", "width": 1100, "height": 720}` and two palette
entries, `mod.open {name: "graphwatch"}` and `pane.split {direction: "right",
mod: "graphwatch"}`. No layout, keys file or art.

- `main.js` draws the panel, or a graph tab when given `props` `{view: "graph",
  endpoint, base, keyFile, graph, name}`. `graph.js` draws the five views.
- `panel.js` holds state and actions, `model.js` command lines and the folder
  tree, `lite.js` finds programs and Lite, `run.js` the dispatcher, `draft.js`
  the planner, `cards.js` shared pieces, `motion.js` what moves,
  `graph-layout.js` and `graph-views.js` the layouts, `sample.js` and
  `graph-samples.js` what `herdr-app check` draws.
- From `herdr`: `exec`, `hc`, `readTextFile`, `pickFiles`, `pickFolder`,
  `shared`, `setShared`, `theme`, `settings`, `checking`, `props`,
  `closeOverlay`, `run`, `spaces`, `panes`, `window`.
- App commands: `terminal.open`, `tab.new`, `tab.select`, `space.new`.
- Programs: `graphwatch` (`graphs`, `inbox`, `nodes`, `snapshot`, `waterfall`,
  `decide`, `resolve`), `gwlite` (`serve`, `import`, `plan`, `reset`),
  `enforcer dispatch`, `hc` (`run`, `get`, `rm`, `read`), `sh`.
- Programs are looked for on `PATH`, then `~/.local/bin`, `~/go/bin`,
  `/usr/local/bin`, `/opt/homebrew/bin` and, for `gwlite`, the Lite app.

## Watch out

- All plan data comes from `graphwatch --json`. The mod never reads a key; the
  shell that starts **Run** reads Lite's key file and passes it on.
- Lite's key is given to programs for `127.0.0.1` on the port in a live
  `run.json`, checked when they start. A **Terminal view** or dispatcher still
  running after Lite stops would send the key to whoever then holds that port.
- A server you add needs `https://` unless it is on this computer. With no key
  file it gets no key from your environment, only a sign-in saved for it.
  **Hosted** uses your environment and sign-in.
- On **Hosted** without a sign-in the panel only says to run `graphwatch login`.
  Do that once, in a terminal.
- A continuous animation redraws the whole window every frame while it is on
  screen. Do not add one: the running mark uses `.frames`, a few redraws a second. Never start a drawing at zero opacity: a window in the
  background may not advance it.
- A render has 50 ms: draw only what is near the view. Above 500 steps Mycelium's
  dots cannot be clicked; above 3000 steps nothing is drawn.
- Keep the snapshot off view properties (a `WeakMap`).
- **Run** was tried with a stand-in dispatcher, not with real workers.
- A graph tab you renamed is not recognised, so **Open** makes another.
- Windows is not supported.

## Done when

- `herdr-app check mods/graphwatch` passes; it draws sample data and runs
  nothing.
- With `graphwatch` missing, the panel says where it looked and how to get it.
- With Lite running, plans appear in their folders with needs-you counts that
  match `graphwatch inbox <graph>`.
- **Open** shows a tab with every step of the plan, and all five views draw.
- An answer changes nothing until **Confirm**.
- **Run…** shows the cost warning, and **Cancel** starts nothing.
