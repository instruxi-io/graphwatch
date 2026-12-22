# Graph Watch, a mod for the Herdr desktop app

A panel that shows what each plan in graphwatch is doing and what waits on you,
and answers it. It reads and writes only through the `graphwatch` command.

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

- Lists the graphs of an endpoint, those that need you first, and for the chosen
  one its step counts and its needs-you list. The count is the length of
  `graphwatch inbox`, and a step is classed as graphwatch's own views class it.
- Answers an item with the words that item offers. Every answer asks you to
  confirm, and a refusal is shown in the server's own words. A gate that lists
  no options takes a typed decision; unless the gate names which answers
  proceed, any answer lets the work go on.
- **Open** starts `graphwatch --graph <id>` in a terminal on this computer.
- It reads only while it can be seen, and only the needs-you lists of a few
  graphs per pass: with many graphs, the counts of the others are some seconds
  to a minute old.

![Confirming an answer](../pictures/confirm.png)

## Endpoints

| Endpoint | What graphwatch is run with |
| --- | --- |
| Lite (this computer) | `--base` with the port in Lite's `run.json`, and Lite's key file |
| Hosted | nothing: graphwatch's own default server and sign-in |
| One you add | your base URL, and your key file if you name one |

The mod never reads a key. It hands graphwatch the file's path, and Lite's key
file only goes to the port Lite is running on.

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

Linux and macOS; Windows is not supported. Tested with Herdr app 0.1.21 on
Linux, against Graph Watch Lite. The hosted service, macOS and a desktop
launcher start have not been tried.

## Develop

```bash
node --test "mods/**/*.test.js"
herdr-app check mods/graphwatch   # draws sample data, runs nothing
```

`model.js`, `lite.js` and `panel.js` hold what can be tested without the app;
`main.js` is the view.
