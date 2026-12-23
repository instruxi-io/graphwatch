#!/usr/bin/env python3
"""Measures what the Graph Watch mod costs in CPU while its graph tab is on screen.

Run it before a release:  python3 mods/cpucheck/cpucheck.py
README.md beside this file says what it needs, what it measures and where the
limits come from. Exit status: 0 within the limits, 1 over one, 2 not measured.

It starts a headless GNOME Shell, a Graph Watch Lite and the Herdr app in a
bubblewrap sandbox with its own home, sockets, processes and no network, so a
Herdr or Lite already in use is neither seen nor touched.
"""
import argparse, json, os, pathlib, shutil, signal, statistics, subprocess, sys, tempfile, time, urllib.request

VIEWS = ("layers", "branch", "waterfall", "mycelium", "activity")
SIZES = (12, 200)
# Percent of one core for the herdr-app process, median of the samples.
LIMITS = {"idle": 9.0, "running": 15.0}  # README.md says where they come from

W = pathlib.Path("/work")  # the sandbox's only writable folder kept on disk
HERDR = W / "home/.config/herdr-app"
CALLS = W / "calls.log"


class NotMeasured(Exception):
    pass


# ---- outside the sandbox ----

def find(name, env, *places):
    given = os.environ.get(env)
    if given and not os.path.isfile(given):
        raise NotMeasured(f"{env}={given} is not a file")
    for p in (given, shutil.which(name), *(os.path.expanduser(p) for p in places)):
        if p and os.path.isfile(p) and os.access(p, os.X_OK):
            return os.path.realpath(p)
    raise NotMeasured(f"{name} was not found; install it or set {env} to its path")


def outside(a):
    if not sys.platform.startswith("linux"):
        raise NotMeasured("this check runs on Linux only")
    for tool in ("bwrap", "gnome-shell", "dbus-run-session", "gdbus", "gsettings"):
        if not shutil.which(tool):
            raise NotMeasured(f"{tool} is not installed")
    mod = pathlib.Path(a.mod).resolve()
    if not (mod / "mod.json").is_file():
        raise NotMeasured(f"{mod} is not a mod folder")
    programs = {
        "herdr-app": find("herdr-app", "HERDR_APP", "~/.local/bin/herdr-app"),
        "herdr-core": find("herdr-core", "HERDR_CORE", "~/.local/bin/herdr-core"),
        "gwlite": find("gwlite", "GWLITE", "~/.local/bin/gwlite", "~/.local/lib/graphwatch-lite/gwlite"),
    }
    with tempfile.TemporaryDirectory(prefix="gw-cpucheck-") as tmp:
        work = pathlib.Path(tmp)
        (work / "bin").mkdir()
        if os.environ.get("GRAPHWATCH"):
            programs["graphwatch.real"] = find("graphwatch", "GRAPHWATCH")
        else:
            if not shutil.which("go"):
                raise NotMeasured("go is not installed (it builds this checkout's graphwatch); or set GRAPHWATCH")
            root = pathlib.Path(__file__).resolve().parents[2]
            subprocess.run(["go", "build", "-o", work / "bin/graphwatch.real", "."], cwd=root, check=True)
        shutil.copytree(mod, work / "mod")
        shutil.copy(__file__, work / "cpucheck.py")
        cmd = ["bwrap", "--unshare-all", "--die-with-parent", "--clearenv",
               "--ro-bind", "/usr", "/usr", "--ro-bind", "/etc", "/etc", "--ro-bind", "/sys", "/sys",
               "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/run", "--tmpfs", "/var",
               "--bind", work, W]
        for d in ("bin", "sbin", "lib", "lib64"):
            if os.path.islink(f"/{d}"):
                cmd += ["--symlink", os.readlink(f"/{d}"), f"/{d}"]
            elif os.path.isdir(f"/{d}"):
                cmd += ["--ro-bind", f"/{d}", f"/{d}"]
        gpu = [str(p) for p in (pathlib.Path("/dev/dri"), *sorted(pathlib.Path("/dev").glob("nvidia*"))) if p.exists()]
        for p in gpu:
            cmd += ["--dev-bind", p, p]
        if not gpu:
            print("warning: no GPU device found, so drawing is done on the CPU and the limits do not apply", file=sys.stderr)
        for name, path in programs.items():
            cmd += ["--ro-bind", path, W / "bin" / name]
        env = {
            "HOME": W / "home", "XDG_CONFIG_HOME": W / "home/.config", "XDG_DATA_HOME": W / "home/.local/share",
            "XDG_STATE_HOME": W / "home/.local/state", "XDG_CACHE_HOME": W / "home/.cache", "XDG_RUNTIME_DIR": W / "run",
            "GWLITE_HOME": W / "home/lite", "HERDR_APP_HOME": HERDR, "HERDR_APP_NO_UPDATE": 1, "HERDR_APP_NO_SOUND": 1,
            "SHELL": "/bin/bash", "LANG": "C.UTF-8", "PATH": f"{W}/bin:/usr/bin:/bin",
            "XDG_CURRENT_DESKTOP": "GNOME", "XDG_SESSION_TYPE": "wayland",
        }
        for k, v in env.items():
            cmd += ["--setenv", k, str(v)]
        (work / "run").mkdir(mode=0o700)
        (work / "dbus.conf").write_text(
            f'<busconfig><type>session</type><listen>unix:tmpdir={W}/run</listen><apparmor mode="disabled"/>'
            '<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/>'
            '<allow own="*"/></policy></busconfig>')
        cmd += ["dbus-run-session", f"--config-file={W}/dbus.conf", "--", "python3", "-I", W / "cpucheck.py", "--inside",
                "--samples", str(a.samples), "--seconds", str(a.seconds), "--views", ",".join(a.views),
                "--sizes", ",".join(map(str, a.sizes))]
        try:
            code = subprocess.run([str(c) for c in cmd]).returncode
            result = work / "result.json"
            if code or not result.is_file():
                raise NotMeasured(f"the sandbox stopped early (exit {code})")
            return json.loads(result.read_text())
        finally:
            if a.keep:
                keep = pathlib.Path(a.keep)
                keep.mkdir(parents=True, exist_ok=True)
                for f in (*work.glob("*.log"), *work.glob("*.png"), *work.glob("result.json")):
                    shutil.copy(f, keep / f.name)


# ---- inside the sandbox ----

def wait(what, ready, seconds=30):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        got = ready()
        if got:
            return got
        time.sleep(0.25)
    raise NotMeasured(f"{what}: nothing after {seconds} s")


def start(name, *argv):
    with open(W / f"{name}.log", "w") as log:
        return subprocess.Popen([str(x) for x in argv], stdout=log, stderr=log, stdin=subprocess.DEVNULL)


def herdr(*argv):
    try:
        r = subprocess.run(["herdr-app", *map(str, argv)], capture_output=True, text=True, timeout=20)
    except subprocess.TimeoutExpired:
        raise NotMeasured(f"herdr-app {argv[0]} did not answer")
    if r.returncode:
        raise NotMeasured(f"herdr-app {' '.join(map(str, argv))}: {(r.stderr or r.stdout).strip()}")
    return r.stdout


def do(command, **args):
    return herdr("do", command, json.dumps(args))


def read_json(path):
    try:
        return json.loads(path.read_text())
    except (OSError, ValueError):
        return {}


class Lite:
    def __init__(self):
        home = W / "home/lite"
        self.port = wait("Graph Watch Lite", lambda: read_json(home / "run.json").get("port"))
        self.key = wait("Lite's key", lambda: (home / "token").is_file() and (home / "token").read_text().strip())

    def api(self, method, path, body=None):
        req = urllib.request.Request(
            f"http://127.0.0.1:{self.port}/api/v1/graph/{path}", method=method,
            data=None if body is None else json.dumps(body).encode(),
            headers={"X-API-Key": self.key, "Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=20) as r:
            return json.load(r).get("data")

    def plan(self, size, running):
        """A made-up plan: a fifth of its steps done, and three running or none."""
        name = f"Made-up plan, {size} steps, {'running' if running else 'idle'}"
        g = self.api("POST", "graphs", {"slug": f"made-up-{size}-{'running' if running else 'idle'}", "name": name,
                                        "dependency_edge_type": "requires", "mode": "dag"})["id"]
        width = 10 if size >= 50 else 4
        for i in range(size):
            self.api("POST", f"graphs/{g}/nodes", {"key": f"s{i}", "type": "task", "title": f"Step {i}",
                                                   "data": {"acceptance": [f"step {i} is done"]}})
            row, col = divmod(i, width)
            for c in {col, (col + 3) % width} if row else ():
                self.api("POST", f"graphs/{g}/edges", {"from_key": f"s{i}", "to_key": f"s{(row - 1) * width + c}", "type": "requires"})
        done = max(width, size // 5)
        for i in range(done):
            c = self.api("POST", f"graphs/{g}/nodes/s{i}/claim", {"runner": "cpucheck"})
            self.api("POST", f"graphs/{g}/nodes/{c['node_id']}/runs/{c['run_id']}/complete", {
                "status": "succeeded", "data": {"report": "done"},
                "evidence": [{"kind": "command", "cmd": "make check", "exit": 0, "output": "ok"}]})
        runs = [self.api("POST", f"graphs/{g}/nodes/s{done + i}/claim", {"runner": "cpucheck"}) for i in range(3 if running else 0)]
        return {"id": g, "name": name, "runs": runs}

    def keep_running(self, plan):
        """Renews the leases, and says whether every step is still running."""
        for r in plan["runs"]:
            state = self.api("POST", f"graphs/{plan['id']}/nodes/{r['node_id']}/runs/{r['run_id']}/heartbeat", {})
            if (state or {}).get("state") != "ok":
                raise NotMeasured(f"a running step of “{plan['name']}” is no longer running: {state}")


def ticks(pid):
    f = pathlib.Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()
    return int(f[11]) + int(f[12])


def sample(pid, count, seconds):
    hz, out = os.sysconf("SC_CLK_TCK"), []
    for _ in range(count):
        t, c = time.monotonic(), ticks(pid)
        time.sleep(seconds)
        out.append(round((ticks(pid) - c) / hz / (time.monotonic() - t) * 100, 1))
    return out


def reads(what, graph):
    """How many times the mod has read this graph, successfully, with `graphwatch <what>`."""
    if not CALLS.is_file():
        return 0
    return sum(1 for l in CALLS.read_text().splitlines() if l.startswith("0 ") and f" {what} " in f"{l} " and graph in l)


# Stands in front of graphwatch and notes each call, so a tab that shows nothing
# or has stopped reading is not taken for a cheap one.
SHIM = f"""#!/bin/sh
{W}/bin/graphwatch.real "$@"
rc=$?
echo "$rc $*" >> {CALLS}
exit $rc
"""

# The mod draws the view last picked. This picks one without a pointer.
PICKER = """import { View, div } from "gpui-kit";
import { props, setShared } from "herdr";
export default class PickView extends View {
  init() { const v = props()?.view; if (v) setShared("graphwatch.view", v); }
  render() { return div(); }
}
"""


def inside(a):
    (W / "bin/hc").symlink_to("herdr-core")
    (W / "bin/graphwatch").write_text(SHIM)
    (W / "bin/graphwatch").chmod(0o755)
    (HERDR / "mods/cpucheck-pick").mkdir(parents=True)
    shutil.copytree(W / "mod", HERDR / "mods/graphwatch")
    (HERDR / "mods/cpucheck-pick/main.js").write_text(PICKER)
    (HERDR / "mods/cpucheck-pick/mod.json").write_text('{"place": "none", "title": "Pick a view"}')
    version = subprocess.run(["herdr-app", "--version"], capture_output=True, text=True).stdout.split()[-1]
    (HERDR / "update-notes.json").write_text(json.dumps({"last_run": version, "presented": []}))  # no "Updated to" notice
    (HERDR / "shared.json").write_text('{"layout": "main", "frame.welcomed": "skipped"}')
    os.environ["DBUS_SYSTEM_BUS_ADDRESS"] = os.environ["DBUS_SESSION_BUS_ADDRESS"]

    start("gnome-shell", "gnome-shell", "--headless", "--no-x11", "--wayland-display", "cpucheck", "--virtual-monitor", "2600x1500")
    wait("GNOME Shell", lambda: (W / "run/cpucheck").exists(), 60)
    os.environ["WAYLAND_DISPLAY"] = "cpucheck"
    # GNOME starts in its overview, where a window is a thumbnail.
    wait("GNOME's overview to close", lambda: "false" in subprocess.run(
        "gdbus call --session --dest org.gnome.Shell --object-path /org/gnome/Shell --method "
        "org.freedesktop.DBus.Properties.Set org.gnome.Shell OverviewActive '<false>' >/dev/null 2>&1; sleep 1; "
        "gdbus call --session --dest org.gnome.Shell --object-path /org/gnome/Shell --method "
        "org.freedesktop.DBus.Properties.Get org.gnome.Shell OverviewActive", shell=True, capture_output=True, text=True).stdout, 60)
    motion = subprocess.run(["gsettings", "get", "org.gnome.desktop.interface", "enable-animations"], capture_output=True, text=True).stdout.strip()
    if motion != "true":
        raise NotMeasured("animations are turned off in the sandbox, so they would not be measured")
    start("gwlite", "gwlite", "serve", "--port", "0", "--home", W / "home/lite")
    lite = Lite()
    app = start("herdr-app", "herdr-app")
    wait("the Herdr app", lambda: subprocess.run(["herdr-app", "status"], capture_output=True).returncode == 0)
    time.sleep(3)
    herdr("check", HERDR / "mods/graphwatch")
    # A redraw costs more the larger the window is.
    do("window.maximize")
    wait("the window to fill the screen", lambda: read_json(HERDR / "window.json").get("state") == "maximized")
    do("space.new", name="demo", folder=str(W / "home"))
    time.sleep(5)
    rows = [{"size": 0, "state": "-", "view": "(no plan open)", "samples": sample(app.pid, a.samples, a.seconds)}]
    for size in a.sizes:
        for state in ("idle", "running"):
            plan = lite.plan(size, state == "running")
            for view in a.views:
                lite.keep_running(plan)
                rows.append({"size": size, "state": state, "view": view,
                             "samples": attempts(lambda: measure(a, app, lite, plan, view, f"{size}-{state}-{view}"))})
                print(f"  measured {size} steps, {state}, {view}: {rows[-1]['samples']}", file=sys.stderr, flush=True)
    (W / "result.json").write_text(json.dumps(rows))


def attempts(one, tries=3):
    """A busy machine can stall a tab, so a row is tried again; [] when it never worked."""
    for _ in range(tries):
        try:
            return one()
        except NotMeasured as e:
            print(f"  trying again: {e}", file=sys.stderr, flush=True)
            do("tab.close", confirmed=True)
    return []


def measure(a, app, lite, plan, view, tag):
    """The samples of one row. Whatever fails here fails with a tab of ours open, which attempts() closes."""
    do("tab.new", mod="cpucheck-pick", name="pick", props={"view": view})
    wait(f"the choice of {view}", lambda: read_json(HERDR / "shared.json").get("graphwatch.view") == view)
    do("tab.close", confirmed=True)
    g = plan["id"]
    kinds = ["snapshot"] + (["waterfall"] if view in ("waterfall", "activity") else [])
    had = {k: reads(k, g) for k in kinds}
    do("tab.new", mod="graphwatch", name=f"graph: {plan['name']}",
       props={"view": "graph", "endpoint": "lite", "base": "", "keyFile": "", "graph": g, "name": plan["name"]})
    for k in kinds:
        wait(f"{view} to read the plan ({k})", lambda: reads(k, g) > had[k])
    time.sleep(6)  # the first drawing and its one-off motion
    herdr("shot", W / f"{tag}.png")
    before = {k: reads(k, g) for k in kinds}
    out = sample(app.pid, a.samples, a.seconds)
    for k in kinds:
        if reads(k, g) - before[k] < a.samples * a.seconds / 15:
            raise NotMeasured(f"{tag}: the tab stopped reading its plan, so it was not on screen the whole time")
    lite.keep_running(plan)
    do("tab.close", confirmed=True)
    return out


# ---- the table ----

def report(rows, limits):
    print(f"\n{'steps':>5}  {'state':<8} {'view':<15} {'median':>7} {'lowest':>7} {'highest':>8} {'limit':>6}")
    over = missing = 0
    for r in rows:
        s, limit = r["samples"], limits.get(r["state"])
        if not s:
            missing += 1
            print(f"{r['size']:>5}  {r['state']:<8} {r['view']:<15} not measured")
            continue
        mid = statistics.median(s)
        bad = limit is not None and mid > limit
        over += bad
        print(f"{r['size'] or '-':>5}  {r['state']:<8} {r['view']:<15} {mid:>6.1f}% {min(s):>6.1f}% {max(s):>7.1f}% "
              f"{'' if limit is None else f'{limit:g}%':>6}{'  OVER' if bad else ''}")
    print(f"\nPercent of one core, the herdr-app process. Load average now {os.getloadavg()[0]:.0f} on {os.cpu_count()} cores.")
    if over:
        print(f"FAILED: {over} over the limit.")
    if missing:
        print(f"INCOMPLETE: {missing} not measured. Run it again when the machine is less busy.")
    if not over and not missing:
        print("OK: all within the limits.")
    return 1 if over else 2 if missing else 0


def main():
    root = pathlib.Path(__file__).resolve().parent.parent
    p = argparse.ArgumentParser(description="Measures the CPU the Graph Watch mod uses on screen, in a sandbox of its own.")
    p.add_argument("--mod", default=str(root / "graphwatch"), help="the mod folder to measure (default: this checkout's)")
    p.add_argument("--samples", type=int, default=5, help="samples per row (default 5)")
    p.add_argument("--seconds", type=float, default=10, help="seconds per sample (default 10)")
    p.add_argument("--views", type=lambda s: s.split(","), default=list(VIEWS), help="comma-separated (default: all five)")
    p.add_argument("--sizes", type=lambda s: [int(n) for n in s.split(",")], default=list(SIZES), help="steps in the plans (default 12,200)")
    for k, v in LIMITS.items():
        p.add_argument(f"--max-{k}", type=float, default=v, help=f"limit for {k} plans, percent of one core (default {v:g})")
    p.add_argument("--keep", metavar="DIR", help="copy the screenshots, logs and result.json here")
    p.add_argument("--inside", action="store_true", help=argparse.SUPPRESS)
    a = p.parse_args()
    if set(a.views) - set(VIEWS):
        p.error(f"views are {', '.join(VIEWS)}")
    if a.samples < 1 or a.seconds < 1 or min(a.sizes) < 12:
        p.error("at least 1 sample of 1 second, and plans of 12 steps or more")
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(2))  # so the temporary folder is removed
    try:
        if a.inside:
            inside(a)
            return 0
        return report(outside(a), {"idle": a.max_idle, "running": a.max_running})
    except (NotMeasured, subprocess.SubprocessError, OSError) as e:
        print(f"not measured: {e}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
