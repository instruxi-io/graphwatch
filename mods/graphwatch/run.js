// Starting, watching and stopping the Enforcer dispatcher for a plan on Lite,
// and filing a new plan. The dispatcher is the Enforcer plugin's; it is pointed
// at Lite as Lite's contract says: ENFORCER_BASE_URL and ENFORCER_API_KEY. The
// key is read by the shell that starts it, never by this mod. No imports.

/** Older dispatchers can send one server's credential to another, so are not pointed at Lite. */
export const MIN_ENFORCER = "1.15.3";

export function enforcerFit(version) {
  const n = (v) => String(v ?? "").split(".").map(Number);
  const [a, b] = [n(version), n(MIN_ENFORCER)];
  for (let i = 0; i < 3; i++) {
    if ((a[i] || 0) !== b[i]) return (a[i] || 0) > b[i];
  }
  return true;
}

// $1 enforcer, $2 base URL, $3 key file, $4 folder to work in, then what follows
// `dispatch`. Variables that would point it, or its workers, elsewhere are unset.
const SETUP = `
e=$1; base=$2; keyfile=$3; dir=$4; shift 4
unset GRAPH_BASE_URL GRAPH_API_KEY GRAPH_AUTH_HELPER ENFORCER_AGENT_KEY ENFORCER_WORKER_AGENT_ID
PATH="$PATH:$HOME/.local/bin:/usr/local/bin:/opt/homebrew/bin"
if ! command -v node >/dev/null 2>&1; then
  for d in "$HOME"/.nvm/versions/node/*/bin; do [ -x "$d/node" ] && n=$d; done
  [ -n "$n" ] && PATH="$PATH:$n"
fi
export PATH
[ -z "$dir" ] || cd "$dir" || { echo "no such folder: $dir" >&2; exit 1; }
ENFORCER_API_KEY=$(cat "$keyfile") || exit 1
ENFORCER_BASE_URL=$base
export ENFORCER_BASE_URL ENFORCER_API_KEY
`;
export const DISPATCH = `${SETUP}exec "$e" dispatch "$@"\n`;
// `stop` waits for the running workers, up to ten minutes; it is left to do so.
export const STOP = `${SETUP}"$e" dispatch stop "$1" >/dev/null 2>&1 </dev/null &\nsleep 1\n`;

// $1 the folder workers were given. A file in its place, or no permission, fails.
export const MAKE = `mkdir -p -- "$1"`;
// $1 is missing where $2 is a folder: the path was most likely meant to start with ~.
export const UNDER_HOME = `[ ! -e "$1" ] && [ -d "$2" ]`;

/** The sh arguments for one dispatcher command. Lite's key file is named beside Lite's own address only. */
export function dispatchArgs({ enforcer, base, keyFile, dir = "" }, words, script = DISPATCH) {
  if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(base)) throw new Error(`Lite's key is not handed to a dispatcher for ${base}.`);
  return ["-c", script, "sh", enforcer, base, keyFile, dir, ...words];
}

export const startWords = (graph, workers, dir) =>
  [graph, "--workers", String(workers), "--attend", ...(dir ? ["--repo-root", dir] : [])];

/**
 * The server a live dispatcher of `graph` works on, from `dispatch status` with
 * no graph, else "". One on `base` is preferred to one of the same name elsewhere.
 */
export function runningOn(stdout, graph, base) {
  let other = "";
  for (const line of String(stdout).split("\n")) {
    const m = /^running: (\S+)(?: on (\S+))?/.exec(line);
    if (!m || m[1] !== graph) continue;
    if ((m[2] ?? base) === base) return base;
    other ||= m[2];
  }
  return other;
}

/** The part of `dispatch status <graph>` worth a panel: not the commands it prints for a terminal. */
export function statusLines(stdout) {
  const out = [];
  let workers = false;
  for (const line of String(stdout).split("\n")) {
    if (workers && line.startsWith("  ")) out.push(line);
    else if (/^(dispatcher:|workers \(|nodes:|retrying |last line:)/.test(line)) out.push(line);
    workers = line.startsWith("workers (") || (workers && line.startsWith("  "));
  }
  return out.slice(0, 14).map((l) => (l.length > 200 ? `${l.slice(0, 199)}…` : l));
}

/** What the folder given to Run is for: the dispatcher looks there for checkouts, and no more. */
export const folderUse = (folder) =>
  `A step that names a repo checked out in ${folder} is worked in a new git worktree there. Any other step is worked in`
  + ` a scratch folder under ~/.config/enforcer/dispatch, not in that folder.`;

/** Stop lets each running worker finish its step: what the button and the wait after it say. */
export function stopWords(lines) {
  const count = Number((lines ?? []).map((l) => /^workers \((\d+)\)/.exec(l)?.[1]).find(Boolean) ?? 0);
  const steps = count > 1 ? "these steps" : "this step";
  return { label: `Stop after ${steps}`, waiting: `Finishing ${steps}. Nothing new will start.` };
}

export function runSentence({ plan, workers, folder }) {
  return `Start real workers for plan ${plan} on Lite on this computer? This runs up to ${workers} model worker${workers === 1 ? "" : "s"}`
    + ` through \`enforcer dispatch\`, which costs real money until the plan finishes or you stop it.`
    + ` ${folderUse(folder ? `${folder} (created if it does not exist)` : "the folder you choose")}`
    + ` Workers run commands and change files, and may push branches and open pull requests.`;
}

// $1 the graph's id, $2 its slug or "", $3 Lite's port: the launch lines of the
// dispatcher's own log for this plan on this Lite. Reads only.
export const WORKED = `
root="\${ENFORCER_CONFIG_HOME:-$HOME/.config/enforcer}/dispatch"
for f in "$root/$1"@127.0.0.1-*/dispatcher.jsonl \${2:+"$root/$2@127.0.0.1-$3/dispatcher.jsonl"}; do
  [ -f "$f" ] && grep -h '"event":"launch"' "$f" | tail -n 200
done
exit 0
`;

/** Where each step was last worked, by its key: { cwd, scratch }. */
export function parseWorked(stdout) {
  const lines = [];
  for (const raw of String(stdout).split("\n")) {
    try {
      const { ts, event, msg } = JSON.parse(raw);
      const m = event === "launch" && /^launch (\S+) .*? cwd=(.+?) \((.*)\) log=/.exec(msg);
      if (m) lines.push({ ts: String(ts), key: m[1], cwd: m[2], scratch: m[3].startsWith("scratch dir") });
    } catch {
      // a line still being written
    }
  }
  lines.sort((a, b) => a.ts.localeCompare(b.ts));
  return Object.fromEntries(lines.map(({ key, cwd, scratch }) => [key, { cwd, scratch }]));
}

/** The id in `gwlite import`'s "imported <slug> (<id>) hash …". */
export const importedId = (stdout) => /^imported .*\(([0-9a-f-]{36})\)/m.exec(String(stdout))?.[1] ?? "";
