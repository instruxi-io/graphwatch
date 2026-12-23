# Graph Watch, a mod for the Herdr desktop app

A panel that shows what each plan in graphwatch is doing and what waits on you,
and answers it. It reads and answers plans through the `graphwatch` command; **New plan** uses
`gwlite` and **Run** uses `enforcer`.

![The panel](../pictures/panel.png)

## Install

You need the Herdr app and `graphwatch` (see the [top README](../../README.md#install)).
Copy this folder to the app's mods folder. Do not copy over a folder that is
already there.

```bash
mkdir -p ~/.config/herdr-app/mods
test -e ~/.config/herdr-app/mods/graphwatch && echo 'already installed' ||
  cp -R mods/graphwatch ~/.config/herdr-app/mods/graphwatch
herdr-app check ~/.config/herdr-app/mods/graphwatch
```

Then open the command palette and pick **Graph Watch** (a dialog) or
**Graph Watch: open beside** (a pane).

## What it does

- The panel has two columns: the filter, **+ New** and the folders on the left;
  the chosen plan on the right, with **Open**, its progress, what needs you, its
  steps (click one for its description, acceptance, proof and history) and
  **Run…** pinned at the bottom. Narrow panes show one column at a time, with
  **← Plans** to go back. The endpoint is a small menu at the top, and a status
  line appears only when something is wrong.
- Shows an endpoint's graphs in their folders, as the Graph Watch Lite app's
  explorer does: a graph's folder is its `data.folder`. Folders open and close
  (closed ones are remembered), carry the needs-you total of what is under them
  (`…` while some of it is not read yet) and their number of graphs. **Filter
  graphs** matches names. Read only; a folder with no graph in it is not shown.
- For the chosen graph its step counts and its needs-you list. The count is the length of
  `graphwatch inbox`, and a step is classed as graphwatch's own views class it,
  except that a step over its cap is counted by its status, not as over cap.
- Answers an item with the words that item offers. Every answer asks you to
  confirm that names the plan and endpoint, and nothing is sent if Lite or the
  endpoint changed since you were asked. A refusal is shown in the server's own words. A gate that lists
  no options takes a typed decision; unless the gate names which answers
  proceed, any answer lets the work go on.
- **Show in plan** on a needs-you item opens that graph's tab with the step
  selected and in view.
- **Open** draws the plan natively in a tab of its own (below). **Terminal
  view** starts `graphwatch --graph <id>` in a terminal on this computer.
  With no space open on this computer, these and **Show in plan** make one.
- A new dialog or graph tab reads once however hidden the window is; after that
  it reads only while it can be seen (a covered or minimised window counts as
  unseen), and only some needs-you lists per pass:
  12 at a time until all have been read once (about half a minute for 100
  graphs), then 4, so with many graphs a count can be over a minute old.

![Confirming an answer](../pictures/confirm.png)

## Keys

The dialog has the keyboard as soon as it opens; in a pane, click it first.

| In the panel | |
| --- | --- |
| ↑ ↓ | move through folders and graphs; a graph moved to is chosen |
| → ← | open or close a folder; ← on a graph goes to its folder |
| Enter | open the chosen graph's tab; on a folder, open or close it |
| / | type in the filter; ↓ or Enter goes back to the list |
| Esc | close the dialog |

In a graph tab the arrows move between steps, Enter opens a selected group of
finished steps, x folds it again, and Esc closes a step's details.
No key starts a run or answers anything: those take a click and a confirm.

## New plan

On Lite on this computer, **+ New** takes the right side of the panel, with two
ways in.

**Describe it** drafts a plan from what you write, with `gwlite plan`: Lite's own
planner and the model connected in Lite. **Draft plan** calls that model, **which
may cost money**, and so does each **Send changes** (also how a question from the
planner is answered). Enter in the box makes a new line and starts nothing. The
drafted steps are shown; **Accept** saves them as a graph, in a folder if you give
one, and **Cancel draft** gives them up. Nothing is saved as a graph before
**Accept** and nothing is run. A draft being worked on is found again if the
dialog is closed. It needs a Graph Watch Lite that has `gwlite plan` (newer than
0.1.21); an older one says so.

**Import file** files a plan document with `gwlite import`: type its path or pick
the file. A plan document is JSON with a `name`, a `slug` and `nodes` (`key`, `type`,
`title`, `requires`). It lands at the top level (move it into a folder in the Lite
app) and nothing is run.

## Run

**Run…** starts the Enforcer plugin's dispatcher for the chosen plan:
`enforcer dispatch <graph> --workers N --attend --repo-root <folder>`, pointed at
Lite with `ENFORCER_BASE_URL` and `ENFORCER_API_KEY`. **This starts real model
workers, which cost money**, run commands and change files,
and may push branches and open pull requests. It asks first, and the question is
where the number of workers and the folder are set. A folder that does not exist is created when you confirm. There is no default folder:
a run is refused until you give an absolute path (or one starting with `~`).

The folder is where the dispatcher looks for repo checkouts, not where every step
works. A step whose `data.repo` is checked out in it gets a git worktree there
(`<folder>/<repo>-<plan>-<step>`). Any other step works in a scratch folder,
`~/.config/enforcer/dispatch/<plan>@127.0.0.1-<port>/work/<step>`. A step's
detail shows **Worked in**, read from the dispatcher's log on this computer.

While it runs, the panel shows what `enforcer dispatch status` says, and
**Stop after this step** (**these steps** with more than one worker) runs
`enforcer dispatch stop`: no new workers start, but a running one finishes its
step and it can end up done. The panel says so until the dispatcher exits. `--attend` keeps the dispatcher waiting while something
needs you.

The same Run, Stop and status are in the header of a plan's graph tab. There is
none of them while an earlier epoch is shown; **Go to current** returns. A dispatcher already running for
the plan, started here or in a terminal (by id or slug), is shown with the Stop button,
also after the tab is reopened, and no second one is started. Only a dispatcher
working this Lite (`http://127.0.0.1:` and its port) is stopped from here. One
for a plan of the same name on another server, or on a port Lite had before, is
named and left alone; stop it from a terminal. Only a click starts
a run; no key does. There is no palette entry for it, as a palette entry cannot
tell which plan is on screen.

It needs the dispatcher at 1.15.3 or newer (the newest one installed is used)
and is offered for **Lite on this computer only**. For another endpoint start
`enforcer dispatch` yourself. The shell that starts it reads Lite's key file and
passes the key to the dispatcher; the mod itself never reads it.

## Questions

Run, New epoch and every answer ask first, in a dialog over the view. Nothing
behind it can be pressed, and only its buttons confirm: no key does. Esc in a
graph tab closes the dialog; in the Graph Watch window, which is itself a dialog
of Herdr's, Esc closes the whole window and the question with it.

**Browse…** picks the folder holding your repo checkouts (and an added endpoint's key
file) with the system's own picker. The path can also be typed.

## New epoch

**New epoch…** runs the plan again: it shows what `gwlite reset <graph>` would
change and asks. Confirming runs `gwlite reset <graph> --confirm-epoch N`, so
every step is unrun again and earlier runs stay as history. **New epoch and run**
does that and then starts the dispatcher, under one question that states the
cost. It is offered for Lite on this computer only, is refused while a
dispatcher runs for the plan (stop it first) or work is running, and never uses
`--force`. No key starts it.

## The graph tab

**Open** shows the chosen plan drawn natively in a tab of its own, with
`graphwatch`'s marks and colours. It needs a
`graphwatch` with the `snapshot` command; v0.13.2 and older have none. There
**Open** says so and opens nothing, and **Terminal view** and the rest of the
panel work as before.

![The graph tab](../pictures/graph.png)

The header's first row is the plan's name, its epoch, **New epoch…** and
**Run…** or the Stop button, with the dispatcher's status (see [Run](#run)). The second
switches the view (the choice is remembered) and shows the step counts that are
not zero, and zoom where the view has it.

| View | What it draws |
| --- | --- |
| **Layers** | boxes and links, top to bottom, prerequisites above |
| **Branch** | a line a step with coloured rails, as `git log --graph` does; it starts at the top left and only scrolls |
| **Waterfall** | when each step was queued, worked and waiting; idle time is folded |
| **Mycelium** | the whole plan as a circle, first steps in the middle and a ring for each layer, each step near the one it follows; names where they fit, those that need you first; always fitted to the tab; above 500 steps the dots are drawn but not clickable |
| **Activity** | runs starting and ending, newest first (the last 1000) |

Activity is made from the run history in the plan's timeline; it is not the
live event stream. Waterfall and Activity read `graphwatch waterfall` as well.
Zoom is for Layers and Branch; until you use it, a short plan is drawn larger to
fill the tab.

### Motion

A running step's ◐ mark turns (◐ ◓ ◑ ◒, a step every 280 ms, or 600 ms on a plan of more than 50 steps) wherever it is
shown, so it looks at work. The app steps the frames itself, only while the mark
is on screen. A running step, or one that calls for you, has a still glow. A step
that changes state is ringed for a moment, Activity lines slide in and dialogs
rise into place. Nothing else repeats: a continuous animation redraws the whole
window every frame it is on screen. Nothing starts out hidden, so a window in the
background never shows a blank drawing. If the desktop has animations turned off
(GNOME) or Reduce motion on (macOS), nothing moves; the setting is read when the
tab opens.

A large plan's finished steps are drawn as one (`×10 done`). Click it, or select
it and press Enter, to draw them; x on one of them folds them again. **Show all
steps** draws every step.

### Earlier epochs

Once a plan has been reset, **epoch N** at the top lists its epochs; every view
then draws the one chosen. The current one follows later resets. An earlier one
is read-only and says so: no answer cards, nothing needs you.

A server keeps only the runs of a past epoch, so that is what is drawn: the
plan's steps as they are **now** (less those added after the epoch ended), each
as its last run of that epoch left it, or **not run**. Step states, links and
questions as they were then are not kept. Waterfall and Activity are built from
those runs alone, so they show no queued or waiting time.

Click a step for its details at the side. What it needs from you appears under
the drawing as the same card the panel shows, with the same confirm and the same
checks on the endpoint. Items that belong to no drawn step are listed there all
the time. The tab reads again every few seconds while it is on screen. If Lite
stops, the last drawing stays, marked as such, with nothing to answer.

**Open** goes back to a graph's tab if one is open. A read that takes long is
given as long again (at most 30 seconds) before the next. After a failed read
nothing can be answered until one succeeds.

A tab stays with the endpoint it was opened for: if that endpoint is removed,
the tab says so and reads nothing.

## Endpoints

| Endpoint | What graphwatch is run with |
| --- | --- |
| Lite (this computer) | `--base` with the port in Lite's `run.json`, and Lite's key file |
| Hosted | nothing: graphwatch's own default server and sign-in |
| One you add | your base URL, and your key file if you name one |

The mod never reads a key (see **Run** for the dispatcher). It hands graphwatch
and the dispatcher's shell the path of Lite's key file. When one of them is
started, Lite's address is the port in a `run.json` whose own process holds that
port (checked on Linux; macOS cannot tell) and answers with its instance id.

**For a dispatcher that check is made at the start only.** It keeps running
with that port and key. If Lite stops and another user of this computer then
listens on the same port, it sends that program Lite's key, so stop dispatchers
before you stop Lite. `graphwatch` v0.31.0 and newer (the **Terminal view**)
checks every connection before it sends Lite's key; on macOS and Windows that
check is weaker, see
[Server and credentials](../../README.md#server-and-credentials).

An endpoint you add needs `https://` unless it is on this computer; one saved
earlier with `http://` to another machine is no longer listed. A key file of
Lite's is only accepted for the port Lite is running on.

With no key file, an endpoint you add is run without `GRAPH_API_KEY`,
`ENFORCER_API_KEY` and `GRAPH_AUTH_HELPER`, so it gets only a sign-in saved for
that server: `graphwatch login --base <url>` keeps one per server, and the
Enforcer plugin's is [sent only to its own](../../README.md#auth). **Hosted**
keeps your environment: it follows `GRAPH_BASE_URL` and `ENFORCER_BASE_URL` and
uses those variables, so check them if it shows something you did not expect.

## Start Lite

When Lite is installed and not running, **Start Lite** runs `gwlite serve` in a
herdr-core terminal, so it keeps running when the window closes. A Lite that is
already running, the desktop app's included, is used as it is.

## Where programs are looked for

A desktop launcher often gives an app a short `PATH`, so after `PATH` the mod
looks in `~/.local/bin`, `~/go/bin`, `/usr/local/bin` and `/opt/homebrew/bin`
(and for `gwlite`, in the Graph Watch Lite app). Put the program in one of those
if the panel says it cannot find it.

![Nothing installed](../pictures/missing.png)

## Limits

Linux and macOS; Windows is not supported. A `graphwatch` whose `snapshot` has
no `--open` or `--epoch` cannot open a folded group or draw an earlier epoch. Tested with Herdr app 0.1.21 on
Linux, against Graph Watch Lite, and for reading against the hosted service.
**Run** was tried with a stand-in dispatcher, not with real workers. Answering
and **Terminal view** on the hosted service, plan folders there, a server you
add, macOS and a desktop launcher start have not been tried.

## Develop

```bash
node --test "mods/**/*.test.js" "mods/**/*.test.mjs"
herdr-app check mods/graphwatch   # draws sample data, runs nothing
```

Before a release, measure what the graph tab costs in CPU:
`python3 mods/cpucheck/cpucheck.py` ([what it needs](../cpucheck/README.md)).

`model.js`, `lite.js`, `run.js`, `panel.js`, `graph-layout.js` and `graph-views.js`
hold what can be tested without the app; `main.js` and `graph.js` draw.
