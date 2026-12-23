// Finding the programs, and Graph Watch Lite: whether it runs, and starting it.
// Lite's data directory is $GWLITE_HOME, else the user config directory plus
// "graphwatch-lite"; `gwlite serve` writes run.json {pid, port, ...} there, and
// its key is the file "token". Nothing here reads that file. No imports.

export const LITE_NAME = "graphwatch-lite";
const HEALTH_MS = 2000;

// The app's PATH is the desktop session's, which need not hold the folders a
// person installs programs into, so those are looked in too.
export const LOCATE = `
find_bin() {
  name=$1; shift
  p=$(command -v "$name" 2>/dev/null) && { printf '%s' "$p"; return; }
  for p in "$@"; do [ -f "$p" ] && [ -x "$p" ] && { printf '%s' "$p"; return; }; done
}
os=$(uname -s)
if [ -n "$GWLITE_HOME" ]; then
  case $GWLITE_HOME in /*) lite=$GWLITE_HOME ;; *) lite=$PWD/$GWLITE_HOME ;; esac
elif [ "$os" = Darwin ]; then lite="$HOME/Library/Application Support/graphwatch-lite"
else lite="\${XDG_CONFIG_HOME:-$HOME/.config}/graphwatch-lite"; fi
printf 'userHome=%s\\n' "$HOME"
printf 'liteHome=%s\\n' "$lite"
printf 'graphwatch=%s\\n' "$(find_bin graphwatch "$HOME/.local/bin/graphwatch" "$HOME/go/bin/graphwatch" /usr/local/bin/graphwatch /opt/homebrew/bin/graphwatch)"
ver() {
  p=$(readlink -f "$1" 2>/dev/null || printf '%s' "$1")
  sed -n 's/.*"version"[: ]*"\\([0-9.]*\\)".*/\\1/p' "$(dirname "$(dirname "$p")")/package.json" 2>/dev/null | head -n1
}
# The newest of the dispatchers installed: an old one must not win by being first on PATH.
printf 'enforcer=%s\\n' "$(for c in "$(command -v enforcer 2>/dev/null)" "$HOME/.local/bin/enforcer" /usr/local/bin/enforcer /opt/homebrew/bin/enforcer "$HOME"/.claude/plugins/cache/instruxi/enforcer/*/bin/enforcer "$HOME"/.nvm/versions/node/*/bin/enforcer; do
  [ -n "$c" ] && [ -x "$c" ] || continue
  v=$(ver "$c"); [ -n "$v" ] && printf '%s %s\\n' "$v" "$c"
done | sort -t. -k1,1n -k2,2n -k3,3n | tail -n1)"
printf 'gwlite=%s\\n' "$(find_bin gwlite "$HOME/.local/bin/gwlite" "$HOME/go/bin/gwlite" "$HOME/.local/lib/graphwatch-lite/gwlite" /usr/local/bin/gwlite /opt/homebrew/bin/gwlite /Applications/gwlite_app.app/Contents/MacOS/gwlite "$HOME/Applications/gwlite_app.app/Contents/MacOS/gwlite")"
`;

// Is the pid run.json names alive, and (Linux) is it the one listening on the port?
export const PROCESS = `
kill -0 "$1" 2>/dev/null || { echo dead; exit 0; }
[ -r "/proc/$1/net/tcp" ] && ls -l "/proc/$1/fd" >/dev/null 2>&1 || { echo unknown; exit 0; }
hex=$(printf ':%04X' "$2")
inodes=" $(ls -l "/proc/$1/fd" 2>/dev/null | sed -n 's/.*socket:\\[\\([0-9]*\\)\\].*/\\1/p' | tr '\\n' ' ') "
for inode in $(cat "/proc/$1/net/tcp" "/proc/$1/net/tcp6" 2>/dev/null | awk -v p="$hex" '$4 == "0A" && substr($2, length($2) - 4) == p { print $10 }'); do
  case $inodes in *" $inode "*) echo holds; exit 0 ;; esac
done
echo other
`;

export function parseLocate(stdout) {
  const out = {};
  for (const line of String(stdout).split("\n")) {
    const i = line.indexOf("=");
    if (i > 0) out[line.slice(0, i)] = line.slice(i + 1);
  }
  return out;
}

export async function locate(host) {
  const r = await host.exec("sh", ["-c", LOCATE]);
  if (r.code !== 0) throw new Error(r.stderr.trim() || `sh exited ${r.code}`);
  return parseLocate(r.stdout);
}

export function parseRunInfo(text) {
  try {
    const j = JSON.parse(text);
    const pid = Number(j.pid), port = Number(j.port);
    if (!Number.isInteger(pid) || pid <= 0 || !Number.isInteger(port) || port <= 0 || port > 65535) return null;
    return { pid, port, instance: typeof j.instance === "string" ? j.instance : "" };
  } catch {
    return null;
  }
}

const stopped = (reason) => ({ running: false, port: null, reason });

/**
 * Whether Lite is running: run.json's process is alive and what answers its
 * port is that Lite. The open Health call is the only one made here, and it
 * carries no credential.
 */
export async function probeLite(host, liteHome) {
  const text = await host.readTextFile(`${liteHome}/run.json`);
  if (text === null) return stopped("Graph Watch Lite is not running.");
  const info = parseRunInfo(text);
  if (!info) return stopped("Graph Watch Lite's run.json cannot be read.");
  const proc = (await host.exec("sh", ["-c", PROCESS, "sh", String(info.pid), String(info.port)])).stdout.trim();
  if (proc === "dead") return stopped("Graph Watch Lite is not running (its last run left run.json behind).");
  // A port that accepts and never answers must not hold the panel up.
  const health = await Promise.race([host.health(info.port), host.sleep(HEALTH_MS).then(() => null)]);
  if (!health) return stopped(`Nothing answers on Graph Watch Lite's port ${info.port}.`);
  // The process run.json names must be what holds the port (where that can be
  // told: Linux), and an instance id in run.json must be the one that answers.
  const same = proc !== "other" && (!info.instance || health.instance === info.instance);
  if (!same) return stopped(`Port ${info.port} is held by another program, not the Lite that wrote run.json.`);
  return { running: true, port: info.port, reason: "" };
}

export const runArgs = (gwlite, liteHome) =>
  // --home is explicit: herdr-core does not hand GWLITE_HOME to the program it runs.
  ["run", "--bg", "--json", "--name", LITE_NAME, "--", gwlite, "serve", "--home", liteHome];

/** Whether `hc get --json` shows a terminal whose program is over. */
export function ended(getJson) {
  try {
    return JSON.parse(getJson).state === "finished";
  } catch {
    return false;
  }
}

/**
 * Start Lite in a herdr-core terminal, which outlives the window. A running
 * Lite (the desktop app's too) is used as it is, and a second press finds the
 * name taken. Resolves with the probe once it answers.
 */
export async function startLite(host, { gwlite, liteHome }, { tries = 40, wait = 250 } = {}) {
  let state = await probeLite(host, liteHome);
  if (state.running) return state;
  let r = await host.hc(runArgs(gwlite, liteHome));
  if (r.code !== 0 && /name_taken/.test(r.stdout + r.stderr)) {
    // A core that ended may keep its name until its terminal is removed.
    const got = await host.hc(["get", LITE_NAME, "--json"]);
    if (got.code === 0 && ended(got.stdout)) {
      await host.hc(["rm", LITE_NAME]);
      r = await host.hc(runArgs(gwlite, liteHome));
    } else r = { code: 0, stdout: "", stderr: "" };
  }
  if (r.code !== 0) throw new Error(`herdr-core could not start it: ${(r.stderr || r.stdout).trim()}`);
  for (let i = 0; i < tries; i++) {
    await host.sleep(wait);
    state = await probeLite(host, liteHome);
    if (state.running) return state;
    const got = await host.hc(["get", LITE_NAME, "--json"]);
    if (got.code === 0 && ended(got.stdout)) break;
  }
  const log = await host.hc(["read", LITE_NAME]);
  const tail = String(log.stdout).trim().split("\n").slice(-8).join("\n");
  throw new Error(`Graph Watch Lite did not come up.\n${tail || state.reason}`);
}
