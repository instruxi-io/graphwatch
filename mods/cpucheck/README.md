# CPU check for the Graph Watch mod

Run it by hand before a release that changes `mods/graphwatch`. It takes about
20 minutes; CI does not run it.

```bash
python3 mods/cpucheck/cpucheck.py                            # everything
python3 mods/cpucheck/cpucheck.py --samples 2 --sizes 12     # a quick look
python3 mods/cpucheck/cpucheck.py --keep /tmp/cpucheck       # keep the screenshots and logs
python3 mods/cpucheck/cpucheck.py --mod <another mod folder> # compare a version
```

It opens made-up plans of 12 and 200 steps, idle and with three steps running,
in each of the five views, and takes five 10-second samples of each. The table
gives the median, lowest and highest. **A row fails when its median is over the
limit.** Exit status: 0 within the limits, 1 over one, 2 not measured.

## What it needs

Linux, with GNOME Shell and a GPU the Herdr app can draw with. It has only been
run on one machine (Ubuntu, GNOME Shell 49, Herdr app 0.1.21, Graph Watch Lite
0.1.22). Another distribution, GPU or GNOME version may need changes, and it
does not work on macOS, without GNOME Shell, or on a CI runner without a GPU.

| Program | Looked for |
| --- | --- |
| `bwrap` (bubblewrap, allowed to make user namespaces), `gnome-shell`, `dbus-run-session`, `gdbus`, `gsettings`, `python3` | under `/usr` |
| `herdr-app`, `herdr-core` | `PATH`, `~/.local/bin`, or `HERDR_APP`, `HERDR_CORE` |
| `gwlite` | `PATH`, `~/.local/bin`, the Graph Watch Lite app, or `GWLITE` |
| `go`, to build this checkout's `graphwatch` | `PATH`; or set `GRAPHWATCH` to a built one |

Everything runs in a sandbox with its own home, processes and sockets and no
network. A Herdr window or a Lite you have open is not touched.

## What it measures

The processor time of the `herdr-app` process, as a percentage of one core, with
the plan's tab on screen in a maximised 2600 by 1500 window. Not counted: the
`graphwatch` commands the mod runs, the compositor and the GPU. Nor does it cover
the panel, a minimised window, or the brief motion when a step changes state.

A row counts only if the tab kept reading its plan while it was sampled, so a
tab that is hidden or has stalled is not taken for a cheap one. Such a row is tried
three times, then reported as not measured. That happens when the computer is very
busy. The check does not look at the drawing itself: `--keep` saves a screenshot of
each row.

## The limits

**9% idle, 15% running**, from full runs on one 12-core computer that was also
doing other work. Medians, lowest row to highest:

| Mod | Idle | Running | Result |
| --- | --- | --- | --- |
| #119 (turning mark), two runs | 1.7–4.6% | 4.5–11.7% | passes |
| #116 (nothing repeats), one run | 3.2–6.0% | 2.6–4.8% | passes |
| before #113 | 2.3–4.8% | 3.2–36.2% | fails in 4 rows, 20–36% |
| before #112 | 2.7–5.0% | 2.4–54.0% | fails in 8 rows, 18–54% |

With no plan open the app used 0.4–1.0%. The row nearest its limit is Layers with
200 steps running (11.0% and 11.7%): the mark turns there, and each turn redraws
the window. Waterfall with 200 steps running moved by 3.2 points between the two #119 runs, so a
smaller rise than that is noise.

Another computer has other numbers. Measure a version you know is good there first,
and set `--max-idle` and `--max-running` from it. Raise the limits here only
together with a new row in this table.
