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
  { state: "not_run", mark: "○", color: "#5c6276", label: "not run" },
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

export const SIZE = { minW: 132, maxW: 224, h: 52, gapX: 20, rowH: 102, pad: 16 };
export const ZOOM = { min: 0.5, max: 1, step: 0.1 };
export const sized = (zoom = 1) =>
  Object.fromEntries(Object.entries(SIZE).map(([k, v]) => [k, Math.round(v * zoom)]));
// How far a small plan is enlarged on its own to use a wide pane.
export const FIT_MAX = 1.4;
export const zoomed = (zoom, by) => Math.round(Math.min(ZOOM.max, Math.max(ZOOM.min, zoom + by)) * 10) / 10;

// Past this many steps the plan is not laid out at all; the view points at the
// terminal instead.
export const MAX_STEPS = 3000;

// How far out a plan may be zoomed in a view of this size: far enough for a
// small plan, but not so far that more steps are in reach than one render (50 ms
// in the app) can draw. `margin` is how far past the view is drawn.
export const MAX_DRAWN = 500;
export const NEAR = 160;
export function minZoom(snapshot, view, margin = NEAR) {
  const nodes = snapshot?.nodes ?? [];
  if (nodes.length <= MAX_DRAWN) return ZOOM.min;
  const layers = new Map();
  for (const n of nodes) layers.set(n.layer, (layers.get(n.layer) ?? 0) + 1);
  let widest = 1;
  for (const count of layers.values()) widest = Math.max(widest, count);
  for (let zoom = ZOOM.min; zoom < ZOOM.max; zoom = zoomed(zoom, ZOOM.step)) {
    const size = sized(zoom);
    // One more each way, for the boxes cut by an edge of the view.
    const across = Math.min(widest, Math.ceil((view.w + 2 * margin) / (size.minW + size.gapX)) + 1);
    const down = Math.min(layers.size, Math.ceil((view.h + 2 * margin) / size.rowH) + 1);
    if (across * down <= MAX_DRAWN) return zoom;
  }
  return ZOOM.max;
}

// The size a plan opens at when nobody has zoomed: enlarged while all of it
// still fits the view, else full size.
export function fitZoom(snapshot, view) {
  const natural = layout(snapshot, 0, 1);
  const fit = Math.min(view.w / natural.width, view.h / natural.height);
  return Math.max(1, Math.min(FIT_MAX, Math.floor(fit * 20) / 20));
}

// Places each node at the layer and order the snapshot gives it. An edge runs
// `from` the prerequisite `to` the step that needs it; the line is drawn from
// the higher of the two to the lower, which in a cycle is the other way round.
// `width` is the room there is; a layer too wide for it scrolls.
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
  let widest = 1;
  for (const r of rows) widest = Math.max(widest, r.length);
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
  const edges = [], needs = new Map(), unblocks = new Map();
  const add = (map, id, node) => (map.get(id) ?? map.set(id, []).get(id)).push(node);
  const seen = new Set();
  const drawn = [];
  for (const e of snapshot?.edges ?? []) {
    const from = at.get(e.from), to = at.get(e.to);
    if (!from || !to || from === to) continue;
    const key = e.from + "\u0000" + e.to;
    if (seen.has(key)) continue;
    seen.add(key);
    add(needs, e.to, from.node);
    add(unblocks, e.from, to.node);
    const [above, below] = from.row <= to.row ? [from, to] : [to, from];
    // The second edge of a two-step cycle runs beside the first, not over it.
    const beside = seen.has(e.to + "\u0000" + e.from) ? Math.round(12 * zoom) : 0;
    drawn.push({ e, from, to, above, below, beside });
  }
  // Each edge leaves and arrives at its own place along a card, ordered by where
  // the other end is, so the lines do not knot at one point.
  const out = ports(drawn, "above", "below", size), into = ports(drawn, "below", "above", size);
  const lanes = new Map();
  for (const item of drawn) {
    const { e, from, to, above, below, beside } = item;
    const segs = route(above, below, placed, size, out.get(item) + beside, into.get(item) + beside, lanes);
    let x1 = Infinity, y1 = Infinity, x2 = -Infinity, y2 = -Infinity;
    for (const [ax, ay, bx, by, cy = by] of segs) {
      x1 = Math.min(x1, ax, bx); x2 = Math.max(x2, ax, bx);
      y1 = Math.min(y1, ay, by, cy); y2 = Math.max(y2, ay, by, cy);
    }
    const last = segs[segs.length - 1];
    edges.push({
      from: e.from, to: e.to, above: above.node.id, below: below.node.id,
      kind: edgeKind(from.node, to.node), segs, box: [x1, y1, x2, y2],
      x1: segs[0][0], y1: segs[0][1], x2: last[2], y2: last[3],
    });
  }
  return { rows: placed, at, edges, needs, unblocks, size, width: canvas, height: rows.length * size.rowH };
}

// How far from the middle of card `near` each edge meets it.
function ports(drawn, near, far, size) {
  const groups = new Map();
  for (const item of drawn) (groups.get(item[near]) ?? groups.set(item[near], []).get(item[near])).push(item);
  const out = new Map();
  for (const [box, list] of groups) {
    list.sort((a, b) => a[far].x - b[far].x);
    const apart = Math.min(Math.round(size.gapX * 0.6), Math.floor((box.w * 0.6) / list.length));
    list.forEach((item, i) => out.set(item, Math.round((i - (list.length - 1) / 2) * apart)));
  }
  return out;
}

// An edge as pieces [x0, y0, x1, y1, bend?], each a curve between two heights
// or a straight drop. Curves stay in the space between layers; a layer the edge
// skips is crossed straight down, in the gap between two of its boxes.
function route(above, below, rows, size, leave, arrive, lanes) {
  const x1 = above.x + above.w / 2 + leave, x2 = below.x + below.w / 2 + arrive;
  const y1 = above.y + above.h;
  if (above.row === below.row) {
    // Two steps of one layer (only in a cycle): an arc under them.
    return [[x1, y1, x2, y1, y1 + Math.round((size.rowH - size.h) * 0.7)]];
  }
  const segs = [];
  let x = x1, y = y1;
  for (let r = above.row + 1; r < below.row; r++) {
    const first = rows[r][0];
    const step = first.w + size.gapX, start = first.x - size.gapX / 2;
    const ideal = x1 + (x2 - x1) * ((r - above.row) / (below.row - above.row));
    const gap = Math.max(0, Math.min(rows[r].length, Math.round((ideal - start) / step)));
    // Edges sharing a gap are spread a little so they stay apart.
    const at = `${r}:${gap}`, taken = lanes.get(at) ?? 0;
    lanes.set(at, taken + 1);
    const lane = start + gap * step + [0, 1, -1, 2, -2][taken % 5] * size.gapX * 0.16;
    segs.push([x, y, lane, first.y], [lane, first.y, lane, first.y + first.h]);
    x = lane;
    y = first.y + first.h;
  }
  segs.push([x, y, x2, below.y]);
  return segs;
}

// The boxes and edges that touch a rectangle of the canvas.
export function visible(plan, { x, y, w, h }) {
  const rows = plan.rows.map((row, i) => {
    if ((i + 1) * plan.size.rowH < y || i * plan.size.rowH > y + h) return [];
    const step = row[0].w + plan.size.gapX;
    const first = Math.max(0, Math.floor((x - row[0].x) / step));
    const end = Math.max(0, Math.ceil((x + w - row[0].x) / step));
    return row.slice(first, end);
  });
  const edges = plan.edges.filter(({ box }) => box[0] <= x + w && box[2] >= x && box[1] <= y + h && box[3] >= y);
  return { rows, edges };
}

// Where to scroll to have a box in the middle across, under one layer of context.
export const toShow = (box, plan, view) =>
  within({ x: box.x + box.w / 2 - view.w / 2, y: (box.row - 1) * plan.size.rowH }, plan, view);

// Where to scroll so the middle of the view still shows what it showed.
export function afterZoom(offset, view, from, to) {
  const scale = to.size.rowH / from.size.rowH;
  return within({
    x: to.width / 2 + (offset.x + view.w / 2 - from.width / 2) * scale - view.w / 2,
    y: (offset.y + view.h / 2) * scale - view.h / 2,
  }, to, view);
}

const within = ({ x, y }, plan, view) => ({
  x: Math.max(0, Math.min(x, plan.width - view.w)),
  y: Math.max(0, Math.min(y, plan.height - view.h)),
});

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
  // An earlier epoch counts only what it has.
  const out = STATES.filter((s) => (s.always && !snapshot?.history) || sum.get(s.state)).map((s) => ({ ...s, count: sum.get(s.state) ?? 0 }));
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
  return {
    node: box.node,
    row: box.row,
    needs: plan.needs.get(id) ?? [],
    unblocks: plan.unblocks.get(id) ?? [],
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

// The step an arrow goes to: along its layer, or to the nearest one above or
// below. With none selected, where the plan opens: the first layer with work.
export function stepTo(plan, selected, key) {
  if (!plan?.rows.length || !["up", "down", "left", "right"].includes(key)) return null;
  const box = plan.at.get(selected);
  if (!box) {
    const row = plan.rows[focusRow(plan)];
    const busy = row.find((b) => ["running", "ready", "decide"].includes(b.node.state));
    return (busy ?? row[Math.floor(row.length / 2)]).node.id;
  }
  const row = plan.rows[box.row];
  if (key === "left" || key === "right") {
    return (row[row.indexOf(box) + (key === "left" ? -1 : 1)] ?? box).node.id;
  }
  const next = plan.rows[box.row + (key === "up" ? -1 : 1)];
  if (!next) return box.node.id;
  const middle = (b) => b.x + b.w / 2;
  return next.reduce((best, b) => (Math.abs(middle(b) - middle(box)) < Math.abs(middle(best) - middle(box)) ? b : best)).node.id;
}
