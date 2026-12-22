// The plan graph's pure half: how a step is marked, where it goes, and what
// the side area says about it. No host imports, so it runs outside the app.
// The marks and colours are graphwatch's (look.go).

// In the order graphwatch's legend names them. `always` states are counted in
// the header even at zero.
export const STATES = [
  { state: "done", mark: "●", color: "#40c4a0", label: "done", always: true },
  { state: "running", mark: "◐", color: "#fcba1e", label: "running", always: true },
  { state: "ready", mark: "◎", color: "#c8cede", label: "ready", always: true },
  { state: "waiting", mark: "○", color: "#5c6276", label: "waiting", always: true },
  { state: "failed", mark: "◉", color: "#eb4034", label: "failed", always: true },
  { state: "review", mark: "◈", color: "#fabe3c", label: "review", always: true },
  { state: "decide", mark: "◇", color: "#fabe3c", label: "decide" },
  { state: "held", mark: "◫", color: "#f58246", label: "held" },
  { state: "over_cap", mark: "▲", color: "#f56e5a", label: "over cap" },
  { state: "verifying", mark: "◌", color: "#aa8cfa", label: "verifying" },
  { state: "cancelled", mark: "⊘", color: "#5a5c68", label: "cancelled" },
];
const ALIASES = { needs_review: "review" };
export const FOLDED_MARK = "◆";

export function stateLook(state) {
  const name = ALIASES[state] ?? state;
  const known = STATES.find((s) => s.state === name);
  if (known) return known;
  // A state this mod has not heard of: drawn as waiting, with its own word.
  const waiting = STATES[3];
  return { ...waiting, state: name, label: String(name ?? "unknown").replace(/_/g, " "), always: false };
}

// The states a person acts on keep their word beside the name.
export const needsWord = (state) => state === "decide" || state === "held" || state === "over_cap";

// A colour made for graphwatch's dark screen, made readable on a light theme.
export function onTheme(color, light) {
  if (!light) return color;
  const n = parseInt(color.slice(1), 16);
  const part = (shift) => Math.round(((n >> shift) & 255) * 0.62).toString(16).padStart(2, "0");
  return "#" + part(16) + part(8) + part(0);
}

export function isLight(color) {
  const m = /^#([0-9a-f]{6})/i.exec(String(color ?? ""));
  if (!m) return false;
  const n = parseInt(m[1], 16);
  return 0.299 * (n >> 16) + 0.587 * ((n >> 8) & 255) + 0.114 * (n & 255) > 140;
}

export const SIZE = { minW: 132, maxW: 176, h: 40, gapX: 20, rowH: 92, pad: 16 };
export const ZOOM = { min: 0.5, max: 1, step: 0.1 };
export const sized = (zoom = 1) =>
  Object.fromEntries(Object.entries(SIZE).map(([k, v]) => [k, Math.round(v * zoom)]));
export const zoomed = (zoom, by) => Math.round(Math.min(ZOOM.max, Math.max(ZOOM.min, zoom + by)) * 10) / 10;

// Places each node at the layer and order the snapshot gives it, and each edge
// from the step above to the step below, whichever end the snapshot calls
// `from`. `width` is the room there is; a layer too wide for it scrolls.
export function layout(snapshot, width = 0, zoom = 1) {
  const size = sized(zoom);
  const nodes = snapshot?.nodes ?? [];
  const byLayer = new Map();
  for (const n of nodes) {
    const l = n.layer ?? 0;
    if (!byLayer.has(l)) byLayer.set(l, []);
    byLayer.get(l).push(n);
  }
  const numbers = [...byLayer.keys()].sort((a, b) => a - b);
  const rows = numbers.map((l) =>
    byLayer.get(l).sort((a, b) => (a.order ?? 0) - (b.order ?? 0) || String(a.id).localeCompare(String(b.id))));
  const widest = Math.max(1, ...rows.map((r) => r.length));
  const room = width - 2 * size.pad;
  const w = width
    ? Math.max(size.minW, Math.min(size.maxW, Math.floor((room + size.gapX) / widest) - size.gapX))
    : size.maxW;
  const span = (count) => count * w + (count - 1) * size.gapX;
  const canvas = Math.max(width, span(widest) + 2 * size.pad);
  const at = new Map();
  const placed = rows.map((row, i) => {
    const left = Math.floor((canvas - span(row.length)) / 2);
    return row.map((node, k) => {
      const box = { node, row: i, x: left + k * (w + size.gapX), y: i * size.rowH + size.pad, w, h: size.h };
      at.set(node.id, box);
      return box;
    });
  });
  const edges = [];
  const seen = new Set();
  for (const e of snapshot?.edges ?? []) {
    let a = at.get(e.from), b = at.get(e.to);
    if (!a || !b || a === b) continue;
    if (a.row > b.row) [a, b] = [b, a];
    const key = a.node.id + "\u0000" + b.node.id;
    if (seen.has(key)) continue;
    seen.add(key);
    edges.push({
      above: a.node.id, below: b.node.id, kind: edgeKind(a.node, b.node),
      x1: a.x + w / 2, y1: a.y + size.h, x2: b.x + w / 2, y2: b.y,
    });
  }
  return { rows: placed, at, edges, size, width: canvas, height: rows.length * size.rowH };
}

// What an edge is carrying, as graphwatch colours it (edgeLook in view.go).
export function edgeKind(above, below) {
  if (below.state === "running") return "feeding";
  if (above.state === "done" && below.state === "done") return "settled";
  if (above.state === "done") return "released";
  return "idle";
}

// The counts the header shows: the legend's order, then anything else.
export function headerCounts(snapshot) {
  let counts = snapshot?.counts;
  if (!counts || !Object.keys(counts).length) {
    counts = {};
    for (const n of snapshot?.nodes ?? []) {
      const k = n.folded ? "done" : n.state;
      counts[k] = (counts[k] ?? 0) + (n.folded ? n.folded.count : 1);
    }
  }
  const sum = new Map();
  for (const [k, v] of Object.entries(counts)) {
    const name = ALIASES[k] ?? k;
    sum.set(name, (sum.get(name) ?? 0) + v);
  }
  const out = STATES.filter((s) => s.always || sum.get(s.state)).map((s) => ({ ...s, count: sum.get(s.state) ?? 0 }));
  for (const [k, v] of sum) {
    if (v && !STATES.some((s) => s.state === k)) out.push({ ...stateLook(k), count: v });
  }
  return out;
}

// The label under a step is its key, as in graphwatch's layers view. A folded
// group's key is already the view's label (`×9 build`).
export const nodeName = (node) => node.key || node.title || node.id;

// The inbox items about a node. An item names its node by key; a gate or held
// entry's own id is the node's.
export function itemsFor(snapshot, node) {
  return (snapshot?.needs_you ?? []).filter((i) =>
    (i.node && i.node === node.key) || (i.type !== "review" && i.id === node.id));
}

export function detail(snapshot, plan, id) {
  const box = plan.at.get(id);
  if (!box) return null;
  const ends = (mine, other) =>
    plan.edges.filter((e) => e[mine] === id).map((e) => plan.at.get(e[other]).node);
  return {
    node: box.node,
    row: box.row,
    needs: ends("below", "above"),
    unblocks: ends("above", "below"),
    items: itemsFor(snapshot, box.node),
  };
}

// The first layer with work moving or waiting on a person, as graphwatch
// scrolls to it.
export function focusRow(plan) {
  const i = plan.rows.findIndex((row) =>
    row.some((b) => ["running", "ready", "decide"].includes(b.node.state)));
  return Math.max(i, 0);
}
