// Everything the panel decides that needs no window: endpoints, the command
// lines it runs, what a needs-you item offers, and where a terminal opens.
// No imports, so it runs under `node --test` as well as inside Herdr.

export const POLL_MS = 3000;
/** Graphs whose needs-you list is re-read on one pass, beside the selected one. */
export const PER_PASS = 4;
/** More for lists never read, so folder totals are whole soon after opening. */
export const FIRST_PASS = 12;

export const BUILTIN_ENDPOINTS = [
  { id: "lite", name: "Lite (this computer)", kind: "lite", base: "", keyFile: "" },
  { id: "hosted", name: "Hosted", kind: "url", base: "", keyFile: "" },
];

/** The built-in endpoints and the saved ones; a saved entry that is not usable is left out. */
export function endpoints(saved) {
  const own = Array.isArray(saved) ? saved : [];
  return [...BUILTIN_ENDPOINTS, ...own.filter((e) => e && e.id && !endpointError(e))];
}

/** Why a typed endpoint cannot be saved, or "". */
export function endpointError({ name, base, keyFile }) {
  if (!String(name ?? "").trim()) return "Give the endpoint a name.";
  if (!/^https?:\/\/[^\s/?#@]+(\/[^\s?#]*)?$/.test(String(base ?? "").trim())) {
    return "The base URL must be http(s)://host[:port][/path].";
  }
  const key = String(keyFile ?? "").trim();
  if (key && !/^(\/|~\/)/.test(key)) return "The key file must be an absolute path (or start with ~/).";
  const url = String(base).trim();
  if (/^http:/i.test(url) && !/^http:\/\/(127(\.\d+){3}|localhost|\[::1\])(:\d+)?(\/|$)/i.test(url)) {
    return "Use https:// unless the server is on this computer.";
  }
  return "";
}

export function newEndpoint(saved, { name, base, keyFile }) {
  const used = new Set((saved ?? []).map((e) => e?.id));
  let n = 1;
  while (used.has(`e${n}`)) n++;
  return { id: `e${n}`, name: name.trim(), kind: "url", base: base.trim().replace(/\/+$/, ""), keyFile: String(keyFile ?? "").trim() };
}

/** The port of an http URL on 127.0.0.1, else null. Lite listens there; "localhost" and ::1 may be someone else. */
export function loopbackPort(url) {
  const m = /^http:\/\/127\.0\.0\.1(?::(\d+))?(\/|$)/i.exec(String(url ?? ""));
  return m ? Number(m[1] || 80) : null;
}

const expand = (path, userHome) => (path.startsWith("~/") ? `${userHome}/${path.slice(2)}` : path);

/** An absolute path without "//", "." or "..", so one file has one spelling. */
function normal(path) {
  const parts = [];
  for (const part of path.split("/")) {
    if (part === "..") parts.pop();
    else if (part && part !== ".") parts.push(part);
  }
  return `/${parts.join("/")}`;
}

/**
 * The graphwatch flags for an endpoint, or why it cannot be used now.
 * Lite's key file goes only to the port its live run.json names, so it is
 * never offered to another program that took over an old port.
 */
export function endpointFlags(endpoint, { lite, liteHome, userHome }) {
  const liteKey = `${liteHome}/token`;
  if (endpoint.kind === "lite") {
    if (!lite?.running) return { error: lite?.reason || "Graph Watch Lite is not running." };
    return { flags: ["--base", `http://127.0.0.1:${lite.port}`, "--api-key-file", liteKey] };
  }
  const flags = [];
  if (endpoint.base) flags.push("--base", endpoint.base);
  if (endpoint.keyFile) {
    // What is checked is what graphwatch is given to read.
    const key = normal(expand(endpoint.keyFile, userHome));
    if (key.startsWith(`${normal(liteHome)}/`) && !(lite?.running && loopbackPort(endpoint.base) === lite.port)) {
      return { error: "That key file is Graph Watch Lite's: it is only sent to the port Lite is running on now." };
    }
    flags.push("--api-key-file", key);
  }
  return { flags };
}

/**
 * A word that goes to graphwatch as a positional. graphwatch reads a flag
 * wherever it stands, so a value starting with "-" (a gate option, say) could
 * add one, `--base` among them. Such a value is refused.
 */
export function word(value) {
  const s = String(value ?? "");
  if (!s || s.startsWith("-")) throw new Error(`refusing to pass ${JSON.stringify(s)} to graphwatch`);
  return s;
}

/** Credentials graphwatch takes from the environment and would send to whatever server it is given. */
export const AMBIENT = ["GRAPH_API_KEY", "ENFORCER_API_KEY", "GRAPH_AUTH_HELPER"];

/**
 * The program and arguments for one graphwatch run. A server named with no key
 * file (an added endpoint) gets none of the environment's credentials, only a
 * sign-in saved for that server.
 */
export function command(bin, args) {
  if (!args.includes("--base") || args.includes("--api-key-file")) return [bin, args];
  return ["env", [...AMBIENT.flatMap((name) => ["-u", name]), bin, ...args]];
}

export const graphsArgs = (flags) => ["graphs", "--json", ...flags];
export const inboxArgs = (graph, flags) => ["inbox", word(graph), "--json", ...flags];
export const showArgs = (graph, node, flags) => ["nodes", "show", word(graph), word(node), "--json", ...flags];
export const nodesArgs = (graph, flags) => ["nodes", word(graph), "--json", ...flags];
/** `epoch` 0 is the current one; `all` unfolds everything, `opened` some finished steps. */
export const snapshotArgs = (graph, flags, { epoch = 0, all = false, opened = [] } = {}) => [
  "snapshot", word(graph), "--json",
  ...(epoch ? ["--epoch", String(epoch)] : []),
  ...(all ? ["--condense", "0"] : opened.length ? ["--open", opened.flat().join(",")] : []),
  ...flags,
];
export const timelineArgs = (graph, flags) => ["waterfall", word(graph), "--json", ...flags];
/** What a graph tab is known by: the graph and the endpoint it was opened for. */
export const tabKey = (t) => JSON.stringify([t.endpoint, t.base, t.keyFile, t.graph]);
export const watchArgv = (bin, graph, flags) => command(bin, ["--graph", word(graph), ...flags]).flat();

/** Text fields an item needs beyond its buttons, by the action that takes them. */
const FIELDS = {
  "continue:node_over_cap": [["max_turns", "--max-turns", "new turn cap"], ["max_usd", "--max-usd", "new dollar cap"]],
  "continue:graph_over_budget": [["token_budget", "--token-budget", "new token budget"]],
  "merge:observation_review": [["into", "--into", "merge into (id)"]],
  "reply:a2a_input_required": [["text", "--text", "your reply"]],
  "approve:route_undecided": [["profile", "--profile", "profile id"]],
};

/** What a needs-you item offers: its own buttons, its fields, or why it has none. */
export function itemView(item) {
  const gate = item.type === "gate";
  const words = gate ? item.options ?? [] : item.type === "review" ? item.actions ?? [] : [];
  let none = "";
  if (item.type === "held") none = "Nothing to answer here: open it in the terminal view.";
  else if (!gate && item.type !== "review") none = "graphwatch does not know this kind: answer it in the app.";
  else if (!gate && item.actions === undefined) none = "graphwatch does not know this kind: answer it in the app.";
  else if (!gate && words.length === 0) none = "Nothing resolves this one as it stands now.";
  const free = gate && words.length === 0; // a gate with no options takes a typed decision
  const fields = [];
  if (!none) {
    if (free) fields.push(["decision", "", "your decision"]);
    if (!gate) for (const w of words) fields.push(...(FIELDS[`${w}:${item.item_kind}`] ?? []));
    fields.push(["note", "--note", words.includes("override") ? "note (required to override)" : "note (optional)"]);
  }
  return {
    title: gate ? item.title || item.node : item.title || item.detail || item.item_kind || item.node || item.type,
    kind: gate ? (item.held_why === "gate_held" ? "held gate" : "decision") : item.item_kind || item.type,
    detail: [item.cap, gate || item.detail === item.title ? "" : item.detail].filter(Boolean).join(" · "),
    buttons: none ? [] : free ? ["decide"] : words,
    fields: fields.map(([name, flag, label]) => ({ name, flag, label })),
    none,
  };
}

/**
 * The answer a button press means, fixed at the moment of the press: the
 * command's words (without the endpoint's flags) and the sentence to confirm.
 */
export function answerPlan(graph, item, button, values = {}) {
  const view = itemView(item);
  if (!view.buttons.includes(button)) throw new Error(`${button} is not offered for this item`);
  const note = String(values.note ?? "").trim();
  if (item.type === "gate") {
    const free = view.fields.some((f) => f.name === "decision");
    const decision = free ? String(values.decision ?? "").trim() : button;
    if (!decision) throw new Error("Type the decision first.");
    const args = ["decide", word(graph), word(item.id), word(decision)];
    if (note) args.push(`--note=${note}`);
    const warn = free ? " The gate lists no options: unless it names which answers proceed, any answer lets the work go on." : "";
  return { args, sentence: `Decide “${clean(decision)}” on ${clean(item.node)}?${warn}` };
  }
  const args = ["resolve", word(graph), word(item.id), word(button)];
  const given = [];
  for (const [name, flag] of FIELDS[`${button}:${item.item_kind}`] ?? []) {
    const value = String(values[name] ?? "").trim();
    if (!value) continue;
    args.push(`${flag}=${value}`);
    given.push(`${flag.slice(2)} ${clean(value)}`);
  }
  if (note) args.push(`--note=${note}`);
  const extra = given.length ? ` with ${given.join(", ")}` : "";
  return { args, sentence: `Answer “${clean(button)}”${extra} on ${clean(item.node) || "the graph"}?` };
}

/**
 * A few lines of what a program said, for the panel. graphwatch's list of the
 * places it looked for a credential does not fit, so that says what to do.
 */
export function said(result, base = "") {
  const text = (result.stderr || result.stdout || "").trim().replace(/^graphwatch: /, "");
  if (text.startsWith("no credential found")) {
    return `Not signed in. Run \`graphwatch login${base ? ` --base ${base}` : ""}\` in a terminal.`;
  }
  return text.split("\n").slice(0, 4).join("\n") || `exit ${result.code}`;
}

/** graphwatch's marks and order for the step counts, with the theme colour each takes. */
export const STATES = [
  ["done", "●", "done", "ansi6"],
  ["running", "◐", "running", "ansi3"],
  ["ready", "◎", "ready", "foreground"],
  ["waiting", "○", "waiting", "dim"],
  ["failed", "◉", "failed", "blocked"],
  ["review", "◈", "review", "ansi3"],
  ["decide", "◇", "decide", "ansi3"],
  ["held", "◫", "held", "ansi3"],
  ["over_cap", "▲", "over cap", "blocked"],
  ["verifying", "◌", "verifying", "ansi5"],
  ["cancelled", "⊘", "cancelled", "dim"],
];

const BY_STATUS = { running: "running", failed: "failed", done: "done", cancelled: "cancelled", needs_review: "review", verifying: "verifying" };
const BY_WORK = {
  claimed: "running", looking_for_validation: "verifying", looking_for_arbitration: "review",
  finished: "done", not_yet_available: "waiting",
};

const BY_HELD = { gate_held: "held", over_cap: "over_cap", needs_review: "review" };

/**
 * The class a step is counted as, in the order graphwatch draws it (stepLook):
 * why the server holds it, then a status with its own look, then the server's
 * work_state. Nothing is worked out here: a step with none of these (a server
 * that sends no work_state) is null.
 */
export function stepClass(node, heldWhy) {
  if (heldWhy) return BY_HELD[heldWhy] ?? "held";
  if (BY_STATUS[node.status]) return BY_STATUS[node.status];
  if (node.work_state === "looking_for_work") return node.type === "gate" ? "decide" : "ready";
  if (node.work_state) return BY_WORK[node.work_state] ?? "waiting";
  return null;
}

/**
 * How one step is listed: { mark, label, color (a theme key) }.
 */
export function stepLookOf(node, heldWhy) {
  const c = stepClass(node, heldWhy);
  const [, mark, label, color] = STATES.find(([name]) => name === c) ?? ["", "·", "other", "dim"];
  return { mark, label, color };
}

/**
 * The step counts from `graphwatch nodes --json`, which leaves the dispatcher's
 * lease out: it is bookkeeping, not a step. `items` is the needs-you list,
 * which says which steps are held and why.
 */
export function stepCounts(nodes, items) {
  const held = Object.fromEntries((items ?? []).filter((i) => i.held_why).map((i) => [i.id, i.held_why]));
  const by = {};
  for (const node of nodes ?? []) {
    const c = stepClass(node, held[node.id]) ?? "unknown";
    by[c] = (by[c] ?? 0) + 1;
  }
  const out = STATES.filter(([c]) => by[c] > 0).map(([c, mark, label, color]) => ({ mark, label, color, n: by[c] }));
  if (by.unknown) out.push({ mark: "·", label: by.unknown === 1 ? "other step" : "other steps", color: "dim", n: by.unknown });
  return out;
}

/** The graphs to read the needs-you list of now: the selected one, then the ones read longest ago. */
export function dueGraphs(graphs, counts, selected, perPass = PER_PASS, first = perPass) {
  const at = (g) => counts[g.id]?.at ?? 0;
  const others = graphs.filter((g) => g.id !== selected);
  const unread = others.filter((g) => !counts[g.id]).length;
  const rest = others.sort((a, b) => at(a) - at(b)).slice(0, Math.max(perPass, Math.min(unread, first)));
  return [...graphs.filter((g) => g.id === selected), ...rest].map((g) => g.id);
}

/** Graphs that wait on someone first, then by name. */
export function sortGraphs(graphs, counts) {
  const n = (g) => counts[g.id]?.items?.length ?? 0;
  return [...graphs].sort((a, b) => n(b) - n(a) || String(a.name).localeCompare(String(b.name)));
}

/**
 * Text from a server made safe to show in a question: no control, direction or
 * other invisible characters, one line, and no longer than `max`.
 */
export function clean(text, max = 80) {
  const s = [...String(text ?? "").replace(/\s+/g, " ").replace(/[\p{Cc}\p{Cf}]/gu, "").trim()];
  return s.length > max ? `${s.slice(0, max - 1).join("")}…` : s.join("");
}

/** A folder path as the Lite app reads it: trimmed segments, no empty ones. */
export const cleanFolder = (path) => String(path ?? "").split("/").map((p) => p.trim()).filter(Boolean).join("/");

const byName = (a, b) => a.toLowerCase().localeCompare(b.toLowerCase());

/** A graph's line in its folder: its name, with the slug when a neighbour shares the name. */
export const graphLabel = (graph, graphs) =>
  graph.slug && graphs.some((g) => g.id !== graph.id && g.name === graph.name && (g.folder ?? "") === (graph.folder ?? ""))
    ? `${graph.name} (${graph.slug})`
    : graph.name;

/**
 * Where graphLabel added the slug, the end of it: a narrow list cuts the label
 * off before the part that differs. "" elsewhere.
 */
export const graphTag = (graph, graphs) => {
  if (graphLabel(graph, graphs) === graph.name) return "";
  return graph.slug.length > 10 ? `…${graph.slug.slice(-6)}` : graph.slug;
};

/** The graph's label with its folder, for where the tree is not there to say it. */
export const planName = (graph, graphs) => `${graph.folder ? `${graph.folder}/` : ""}${graphLabel(graph, graphs)}`;

/** A plan as a question names it: cleaned, and with the id, which no name can imitate. */
export const askedName = (graph, graphs) => `“${clean(planName(graph, graphs), 100)}” (${clean(graph.id)})`;

/**
 * The explorer's rows, top to bottom: each folder, its folders, then its graphs,
 * by name. A folder is open unless its path is in `closed`; its `needs` is the
 * needs-you total of everything under it, `partial` while some of that is not
 * read. A filter lists the graphs whose name holds it, with their folder.
 * Folders with no graph are a Lite-only setting and are not shown.
 */
export function directory(graphs, counts, closed, filter = "") {
  const sorted = [...graphs].sort((a, b) => byName(a.name, b.name));
  const needle = filter.trim().toLowerCase();
  if (needle) {
    return sorted.filter((g) => g.name.toLowerCase().includes(needle))
      .map((graph) => ({ kind: "graph", graph, depth: 0, where: graph.folder }));
  }
  const root = { folders: new Map(), graphs: [] };
  for (const graph of sorted) {
    let at = root;
    let path = "";
    for (const name of graph.folder ? graph.folder.split("/") : []) {
      path = path ? `${path}/${name}` : name;
      if (!at.folders.has(name)) at.folders.set(name, { name, path, folders: new Map(), graphs: [] });
      at = at.folders.get(name);
    }
    at.graphs.push(graph);
  }
  const under = (folder) => [...folder.graphs, ...[...folder.folders.values()].flatMap(under)];
  const rows = [];
  const walk = (folder, depth) => {
    for (const child of [...folder.folders.values()].sort((a, b) => byName(a.name, b.name))) {
      const all = under(child);
      const { needs, read } = totals(all, counts);
      const open = !closed.has(child.path);
      rows.push({ kind: "folder", path: child.path, name: child.name, depth, open, count: all.length, needs, partial: read < all.length });
      if (open) walk(child, depth + 1);
    }
    for (const graph of folder.graphs) rows.push({ kind: "graph", graph, depth });
  };
  walk(root, 0);
  return rows;
}

export function totals(graphs, counts) {
  const read = graphs.filter((g) => counts[g.id]?.items);
  return { needs: read.reduce((sum, g) => sum + counts[g.id].items.length, 0), read: read.length, of: graphs.length };
}

export const parseGraphs = (stdout) =>
  (JSON.parse(stdout) ?? []).filter((g) => !g.archived_at).map((g) => ({
    id: g.id, slug: g.slug ?? "", name: clean(g.name || g.slug || g.id) || g.id, folder: cleanFolder(g.data?.folder),
  }));

/**
 * The command that opens argv in a terminal on this computer. The argv holds
 * local paths, so it must not open in a space that lives on another machine.
 */
export function openPlan(argv, spaces) {
  const active = spaces.find((s) => s.active);
  if (active && !active.machine) return { name: "terminal.open", args: { argv, place: "tab", name: "graphwatch" } };
  const local = spaces.find((s) => !s.machine);
  if (local) return { name: "tab.new", args: { space: local.id, argv, name: "graphwatch" } };
  return { name: "space.new", args: { machine: "", argv, name: "graphwatch" } };
}

const tabName = (name) => `graph: ${name}`;

/**
 * Whether tab `id` still shows the graph called `name` in a graph tab: it is
 * there, still under its name, with a pane of this mod. A tab somebody renamed
 * is not taken for it, so at worst a second one opens.
 */
export function isGraphTab(id, name, spaces, panes) {
  return spaces.some((s) => s.tabs?.some((t) => t.id === id && t.name === tabName(name)))
    && panes.some((p) => p.mod === "graphwatch" && p.tab === id);
}

/**
 * The command that opens a graph's native drawing as a tab of this mod. The tab
 * is kept in its space's core, and its props name local paths, so it goes in a
 * space on this computer. Null when there is none.
 */
export function graphPlan({ endpoint, graph, name }, spaces) {
  const args = {
    mod: "graphwatch",
    name: tabName(name),
    props: { view: "graph", endpoint: endpoint.id, base: endpoint.base, keyFile: endpoint.keyFile, graph, name },
  };
  const active = spaces.find((s) => s.active);
  if (active && !active.machine) return { name: "tab.new", args };
  const local = spaces.find((s) => !s.machine);
  return local ? { name: "tab.new", args: { space: local.id, ...args } } : null;
}

/**
 * The tab a copy of this mod is in, when it can be told: the app does not say,
 * but a copy starts as it is first shown, so it is the tab on screen. Null for
 * a copy that is in no tab (an overlay or a layout's own block).
 */
export function ownTab({ overlay, panes, spaces }) {
  if (overlay) return null;
  const tab = spaces.find((s) => s.active)?.tabs.find((t) => t.active)?.id;
  return panes.some((p) => p.mod === "graphwatch" && p.tab === tab) ? tab : null;
}

/** The needs-you items of a snapshot that belong to no drawn step: they are always listed. */
export function looseItems(snapshot, itemsFor) {
  const tied = new Set((snapshot?.nodes ?? []).flatMap((n) => itemsFor(snapshot, n)));
  return (snapshot?.needs_you ?? []).filter((i) => !tied.has(i));
}

/**
 * Whether anybody can see this panel. A copy keeps its timers while its tab is
 * hidden, so without this it would go on running programs for nobody.
 */
export function shown({ window, overlay, panes, spaces, tab: own }) {
  if (window && window.visible === false) return false;
  if (overlay) return true;
  const mine = panes.filter((p) => p.mod === "graphwatch");
  if (mine.length === 0) return true; // a layout's own block
  const tab = spaces.find((s) => s.active)?.tabs.find((t) => t.active)?.id;
  // Other copies (a graph tab beside a panel pane) do not count as this one.
  if (own && mine.some((p) => p.tab === own)) return own === tab;
  return mine.some((p) => p.tab === tab);
}

/**
 * A copy's first read happens however hidden it is: a covered or minimised
 * window reports itself unseen, and would otherwise show nothing at all.
 */
export const mayRead = (visible, hasRead) => visible || !hasRead;

export const rowKey = (row) => (row.kind === "folder" ? `f:${row.path}` : `g:${row.graph.id}`);

/** What an arrow or Enter does in the tree of `directory`: where the cursor goes, and what to do there.
 *  Nothing here starts a run or answers anything. */
export function listKey(rows, cursor, key) {
  if (!rows.length) return { cursor };
  const at = rows.findIndex((r) => rowKey(r) === cursor);
  const to = (i) => {
    const row = rows[i];
    return { cursor: rowKey(row), index: i, ...(row.kind === "graph" ? { act: "select", id: row.graph.id } : {}) };
  };
  if (at < 0) return ["up", "down", "left", "right"].includes(key) ? to(0) : { cursor };
  const row = rows[at];
  const toggle = { cursor, index: at, act: "toggle", path: row.path };
  if (key === "up") return to(Math.max(0, at - 1));
  if (key === "down") return to(Math.min(rows.length - 1, at + 1));
  if (key === "enter") return row.kind === "folder" ? toggle : { cursor, index: at, act: "open", id: row.graph.id };
  if (key === "right" && row.kind === "folder") {
    if (!row.open) return toggle;
    return rows[at + 1]?.depth > row.depth ? to(at + 1) : { cursor };
  }
  if (key === "left") {
    if (row.kind === "folder" && row.open) return toggle;
    for (let i = at - 1; i >= 0; i--) if (rows[i].depth < row.depth) return to(i);
  }
  return { cursor };
}
