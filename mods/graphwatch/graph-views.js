// The plan drawn the other ways graphwatch and the Lite app draw it: Branch
// (tree.go), Waterfall (waterfall.go), Mycelium (mycelium.go) and Activity, the
// run history as a log. No host imports, so it runs outside the app.

import { stateLook, edgeKind } from "./graph-layout.js";

export const VIEWS = [
  { id: "layers", label: "Layers" },
  { id: "branch", label: "Branch" },
  { id: "waterfall", label: "Waterfall" },
  { id: "mycelium", label: "Mycelium" },
  { id: "activity", label: "Activity" },
];
export const viewId = (id) => VIEWS.some((v) => v.id === id) ? id : "layers";
// The views drawn from the plan's timeline, which is a read of its own.
export const wantsTimeline = (id) => id === "waterfall" || id === "activity";

export const LANE_COLORS = [
  "#40c4a0", "#78aafa", "#fabe3c", "#ce8cfa", "#f07050", "#6ec8f0", "#b4d25a", "#f082be",
];
const MAX_LANES = 12;
export const MAX_LOG = 1000;

const push = (map, key, value) => (map.get(key) ?? map.set(key, []).get(key)).push(value);

// What each step needs and unblocks, and the steps by id.
function links(snapshot) {
  const byId = new Map((snapshot?.nodes ?? []).map((n) => [n.id, n]));
  const needs = new Map(), unblocks = new Map(), edges = [], seen = new Set();
  for (const e of snapshot?.edges ?? []) {
    const from = byId.get(e.from), to = byId.get(e.to);
    if (!from || !to || from === to) continue;
    const key = e.from + "\u0000" + e.to;
    if (seen.has(key)) continue;
    seen.add(key);
    push(needs, e.to, from);
    push(unblocks, e.from, to);
    edges.push({ from, to });
  }
  return { needs, unblocks, edges };
}

const inOrder = (nodes) => [...nodes].sort((a, b) =>
  (a.layer ?? 0) - (b.layer ?? 0) || (a.order ?? 0) - (b.order ?? 0) || String(a.id).localeCompare(String(b.id)));

// ---- Branch: one step to a line, rails to what waits on it, as `git log --graph`.
// Anchored top-left and the whole width of the view, so it only ever scrolls down.

export function branchLayout(snapshot, width = 0, zoom = 1) {
  const { needs, unblocks } = links(snapshot);
  const lines = inOrder(snapshot?.nodes ?? []);
  const rowOf = new Map(lines.map((n, i) => [n.id, i]));
  const rowH = Math.round(36 * zoom), lane = Math.round(20 * zoom), pad = 16;
  // A rail for each distinct set of dependents, so a fan-in reads as one branch.
  const bySig = new Map(), rails = [], railOf = new Map();
  lines.forEach((node, row) => {
    const deps = (unblocks.get(node.id) ?? []).map((d) => d.id).filter((id) => rowOf.get(id) > row).sort();
    if (!deps.length) return;
    const sig = deps.join("|");
    let rail = bySig.get(sig);
    if (!rail) {
      rail = { deps, start: row, end: Math.max(...deps.map((id) => rowOf.get(id))), lane: -1 };
      bySig.set(sig, rail);
      rails.push(rail);
    }
    railOf.set(node.id, rail);
  });
  // Rails in start order. One that starts where another ends takes its lane.
  const laneEnd = new Array(MAX_LANES).fill(-1);
  let used = 1;
  for (const rail of rails) {
    let at = laneEnd.indexOf(rail.start);
    if (at < 0) at = laneEnd.findIndex((end) => end < rail.start);
    if (at < 0) continue;
    rail.lane = at;
    laneEnd[at] = rail.end;
    used = Math.max(used, at + 1);
  }
  const waitsOn = new Map();
  for (const rail of rails) for (const id of rail.deps) push(waitsOn, id, rail);
  const x = (l) => pad + l * lane + lane / 2;
  const y = (row) => pad + row * rowH + rowH / 2;
  const cols = lines.map((node, row) => {
    let col = railOf.get(node.id)?.lane ?? -1;
    if (col < 0) col = (waitsOn.get(node.id) ?? []).find((r) => r.lane >= 0 && r.end === row)?.lane ?? -1;
    if (col < 0) {
      const busy = new Set(rails.filter((r) => r.lane >= 0 && r.start <= row && row <= r.end).map((r) => r.lane));
      col = 0;
      while (busy.has(col) && col < MAX_LANES - 1) col++;
    }
    used = Math.max(used, col + 1);
    return col;
  });
  const text = pad + used * lane + 10;
  const canvas = Math.max(width, text + 160);
  const rows = [], at = new Map();
  lines.forEach((node, row) => {
    const hidden = (waitsOn.get(node.id) ?? []).filter((r) => r.lane < 0).length;
    const box = { node, row, x: 0, y: pad + row * rowH, w: canvas, h: rowH, dot: x(cols[row]), col: cols[row], text, hidden };
    rows.push([box]);
    at.set(node.id, box);
  });
  // Each rail runs down its lane and turns off into each step that waits on it.
  const paths = [];
  for (const rail of rails) {
    if (rail.lane < 0) continue;
    const color = rail.lane % LANE_COLORS.length;
    const rx = x(rail.lane), top = y(rail.start), turn = y(rail.end) - rowH / 2;
    if (turn > top) paths.push({ color, y1: top, y2: turn, segs: [[rx, top, rx, turn]] });
    for (const id of rail.deps) {
      const box = at.get(id), by = y(box.row);
      paths.push({ color, to: id, y1: by - rowH / 2, y2: by, segs: [[rx, by - rowH / 2, box.dot, by]] });
    }
  }
  return { kind: "branch", rows, at, needs, unblocks, lines: paths, size: { rowH, pad }, width: canvas, height: lines.length * rowH + 2 * pad };
}

// ---- Mycelium: roots at the centre, a ring for each layer, the whole of it
// always in view. Each step has a slice of the circle inside its parent's, so
// links are short and follow the radius, and the plan fills the circle evenly.

const TWO_PI = 2 * Math.PI;
// An angle as its distance from another, the short way: -PI to PI.
const short = (a) => a - TWO_PI * Math.floor((a + Math.PI) / TWO_PI);
const RING = 96, ROOM = 56, MAX_GROWN = 2.4, DOT = 26, MAX_DOT = 30, MIN_DOT = 5;
// Room kept around the outer ring for its words, in pixels.
const EDGE_X = 76, EDGE_Y = 34;
// Above this many steps none is named: there is no room, and naming costs time.
const MAX_NAMED = 500, MAX_TRIED = 16, LEAN = 0.9, SEARCH = 8000, SQUARE = 48;
const FIRST_NAMED = ["decide", "needs_review", "review", "failed", "held", "over_cap", "running", "verifying", "ready"];

// The middle direction of some angles, or null when they cancel out.
function middle(angles) {
  let x = 0, y = 0;
  for (const a of angles) { x += Math.cos(a); y += Math.sin(a); }
  return Math.hypot(x, y) < 1e-6 ? null : Math.atan2(y, x);
}

const byId = (list, id) => list.find((n) => n.id === id);

// Where each step goes: its ring and angle. The plan is read as a tree, each step
// under one of the nearest steps it waits on; its other links are what decide the
// order of the branches around the circle.
function radial(nodes, needs, unblocks) {
  const ordered = inOrder(nodes);
  const layers = [...new Set(ordered.map((n) => n.layer ?? 0))].sort((a, b) => a - b);
  const depthOfLayer = new Map(layers.map((l, i) => [l, i]));
  const roots = ordered.filter((n) => !(needs.get(n.id) ?? []).some((p) => (p.layer ?? 0) < (n.layer ?? 0)));
  // One first step is the centre; several share the first ring.
  const shift = roots.length === 1 && depthOfLayer.get(roots[0].layer ?? 0) === 0 ? 0 : 1;
  const depth = (n) => depthOfLayer.get(n.layer ?? 0) + shift;
  const near = new Map(), parent = new Map(), kids = new Map([[null, []]]);
  // Each step first gets one child of its own wherever that can be arranged, so
  // that no branch stops short while its neighbour takes two.
  const holds = new Map();
  const claim = (n, tried) => near.get(n.id).some((p) => {
    if (tried.has(p.id)) return false;
    tried.add(p.id);
    if (holds.has(p.id) && !claim(holds.get(p.id), tried)) return false;
    holds.set(p.id, n);
    return true;
  });
  for (const n of ordered) {
    const before = (needs.get(n.id) ?? []).filter((p) => (p.layer ?? 0) < (n.layer ?? 0));
    const nearest = Math.max(...before.map((p) => p.layer ?? 0));
    near.set(n.id, before.filter((p) => (p.layer ?? 0) === nearest));
    if (ordered.length <= MAX_NAMED) claim(n, new Set());
  }
  const matched = new Map([...holds].map(([id, n]) => [n.id, byId(near.get(n.id), id)]));
  for (const n of ordered) {
    // The rest go under whichever has fewest, which spreads a fan of joins.
    const under = matched.get(n.id) ?? near.get(n.id).reduce((best, p) =>
      !best || (kids.get(p.id)?.length ?? 0) < (kids.get(best.id)?.length ?? 0) ? p : best, null);
    parent.set(n.id, under);
    push(kids, under?.id ?? null, n);
  }
  // How far out each ring is, in gaps. A ring of one or two steps, the tail of a
  // plan, sits close to the last, so it does not shrink all the rest; a crowded
  // first ring sits further out.
  const count = [];
  for (const n of ordered) count[depth(n)] = (count[depth(n)] ?? 0) + 1;
  const far = [0];
  for (let d = 1; d < count.length; d++) far[d] = far[d - 1] + (count[d] <= 2 && d > 2 ? 0.5 : d === 1 && count[d] > 20 ? 1.6 : 1);
  // A branch is as wide as its ends need: an end far out needs less of an angle.
  const weight = new Map();
  for (const n of [...ordered].reverse()) {
    const own = 1 / (far[depth(n)] || 1);
    const sum = (kids.get(n.id) ?? []).reduce((t, k) => t + weight.get(k.id), 0);
    weight.set(n.id, Math.max(own, sum));
  }
  let total = kids.get(null).reduce((t, k) => t + weight.get(k.id), 0) || 1;
  // As much again, or what a small plan has to spare, goes by the size of each
  // branch: a heavy one gets the angle to match, and the circle is filled evenly.
  const spare = Math.max(total, (RING * TWO_PI) / ROOM - total);
  const size = new Map();
  for (const n of [...ordered].reverse()) size.set(n.id, 1 + (kids.get(n.id) ?? []).reduce((t, k) => t + size.get(k.id), 0));
  for (const n of ordered) weight.set(n.id, weight.get(n.id) + (spare * size.get(n.id)) / ordered.length);
  total += spare;
  // Rings far enough apart that every end has room.
  const gap = Math.max(RING, (ROOM * total) / TWO_PI);
  const angle = new Map();
  const share = () => {
    const todo = [{ id: null, from: -Math.PI / 2, span: TWO_PI }];
    for (let i = 0; i < todo.length; i++) {
      const { id, from, span } = todo[i];
      const list = kids.get(id) ?? [];
      const sum = list.reduce((t, k) => t + weight.get(k.id), 0);
      const room = id === null ? total : weight.get(id);
      // Children that do not fill their parent's slice sit in the middle of it.
      let at = from + (span * (1 - sum / room)) / 2;
      for (const k of list) {
        const part = (span * weight.get(k.id)) / room;
        angle.set(k.id, at + part / 2);
        todo.push({ id: k.id, from: at, span: part });
        at += part;
      }
    }
  };
  // Branches joined to each other are brought side by side: each is sorted to
  // where the steps it links to are, a few times over.
  const linked = (n) => [...(needs.get(n.id) ?? []), ...(unblocks.get(n.id) ?? [])];
  share();
  for (let pass = 0; pass < 4; pass++) {
    const under = new Map();
    for (const n of [...ordered].reverse()) {
      under.set(n.id, [n, ...(kids.get(n.id) ?? []).flatMap((k) => under.get(k.id))]);
    }
    for (const [id, list] of kids) {
      if (list.length < 2) continue;
      const centre = id === null || !depth(list[0]) ? Math.PI / 2 : angle.get(id) ?? Math.PI / 2;
      const key = new Map(list.map((k) => {
        const mine = new Set(under.get(k.id).map((n) => n.id));
        const out = under.get(k.id).flatMap((n) => linked(n))
          .filter((o) => !mine.has(o.id) && o.id !== id && depth(o) > 0).map((o) => angle.get(o.id));
        const to = out.length ? middle(out) : null;
        return [k.id, short((to ?? angle.get(k.id)) - centre)];
      }));
      list.sort((a, b) => key.get(a.id) - key.get(b.id));
    }
    share();
  }
  // Then each branch is tried in every place among its neighbours, and stays
  // where the links between branches are shortest.
  const across = [];
  for (const n of ordered) {
    for (const p of needs.get(n.id) ?? []) if (parent.get(n.id) !== p) across.push([p, n]);
  }
  const length = () => across.reduce((sum, [p, n]) => {
    const a = far[depth(p)], b = far[depth(n)];
    return sum + Math.sqrt(Math.max(0, a * a + b * b - 2 * a * b * Math.cos(angle.get(p.id) - angle.get(n.id))));
  }, 0);
  // The search costs a step or a link each time, and a render has 50 ms: it gets
  // so much and no more, spent nearest the centre first.
  let budget = SEARCH;
  if (across.length && ordered.length <= MAX_NAMED) {
    let best = length();
    for (let pass = 0; pass < 2; pass++) {
      for (const list of kids.values()) {
        // Too many to try each: they keep the order above.
        if (list.length < 2 || list.length > MAX_TRIED || budget <= 0) continue;
        for (const child of [...list]) {
          let keep = list.indexOf(child);
          for (let to = 0; to < list.length && budget > 0; to++) {
            budget -= ordered.length + across.length;
            list.splice(list.indexOf(child), 1);
            list.splice(to, 0, child);
            share();
            const now = length();
            if (now < best - 1e-9) { best = now; keep = to; }
          }
          list.splice(list.indexOf(child), 1);
          list.splice(keep, 0, child);
        }
      }
    }
    share();
  }
  // An end of a branch off the centre leans a little towards what else it joins,
  // though not onto its neighbours on the ring.
  for (const n of ordered) {
    if (kids.get(n.id)?.length || !depth(n) || (parent.get(n.id) && depth(parent.get(n.id)))) continue;
    const others = linked(n).filter((o) => depth(o) > 0 && o !== parent.get(n.id)).map((o) => angle.get(o.id));
    const to = others.length ? middle(others) : null;
    if (to === null) continue;
    const centre = angle.get(n.id), min = ROOM / (far[depth(n)] * gap);
    let by = Math.max(-LEAN, Math.min(LEAN, short(to - centre)));
    for (const o of ordered) {
      if (o === n || depth(o) !== depth(n)) continue;
      const between = short(angle.get(o.id) - centre);
      if (by > 0 && between > 0) by = Math.min(by, Math.max(0, between - min));
      if (by < 0 && between < 0) by = Math.max(by, Math.min(0, between + min));
    }
    angle.set(n.id, centre + by);
  }
  return { ordered, depth, angle, parent, radiusOf: (d) => far[d] * gap, deepest: far[far.length - 1] * gap || gap };
}

// Names that fit without covering a step or another name: those that matter
// first, under their step, else over it or beside it.
function nameSteps(boxes, dot, font, width, height) {
  if (boxes.length > MAX_NAMED) return;
  // What is taken, by the squares of the view it touches, so that a name is
  // only compared with what is near it.
  const squares = new Map();
  const touched = ([x, y, w, h], visit) => {
    for (let i = Math.floor(x / SQUARE); i <= (x + w) / SQUARE; i++) {
      for (let j = Math.floor(y / SQUARE); j <= (y + h) / SQUARE; j++) if (visit(i * 4096 + j)) return true;
    }
    return false;
  };
  const take = (box) => touched(box, (k) => { push(squares, k, box); });
  const free = (box) => {
    const [x, y, w, h] = box;
    if (x < 0 || y < 0 || x + w > width || y + h > height) return false;
    return !touched(box, (k) => {
      for (const o of squares.get(k) ?? []) {
        if (x < o[0] + o[2] && o[0] < x + w && y < o[1] + o[3] && o[1] < y + h) return true;
      }
      return false;
    });
  };
  for (const b of boxes) take([b.px - dot / 2 - 1, b.py - dot / 2 - 1, dot + 2, dot + 2]);
  const rank = (b) => {
    const i = FIRST_NAMED.indexOf(b.node.folded ? "done" : b.node.state);
    return i < 0 ? FIRST_NAMED.length : i;
  };
  for (const b of [...boxes].sort((a, b) => rank(a) - rank(b) || a.row - b.row)) {
    const name = String(b.node.key || b.node.title || b.node.id);
    const w = Math.round(Math.min(150, name.length * font * 0.58 + 6)), h = font + 4;
    let at = null;
    for (let side = 0; side < 4 && !at; side++) {
      const x = side === 2 ? b.px + dot / 2 + 4 : side === 3 ? b.px - dot / 2 - 4 - w : b.px - w / 2;
      const y = side === 0 ? b.py + dot / 2 + 2 : side === 1 ? b.py - dot / 2 - h - 2 : b.py - h / 2;
      const box = [Math.round(x), Math.round(y), w, h];
      if (free(box)) at = box;
    }
    if (!at) continue;
    take(at);
    b.label = { x: at[0], y: at[1], w, h };
  }
}

export function myceliumLayout(snapshot, width = 800, height = 600) {
  const { needs, unblocks, edges } = links(snapshot);
  const { ordered, depth, angle, parent, radiusOf, deepest } = radial(snapshot?.nodes ?? [], needs, unblocks);
  const radius = deepest;
  // Fitted: the outer ring and its words fill the view, whatever its size. A
  // small plan is not blown up past a point.
  const scale = Math.max(0.001, Math.min(MAX_GROWN, (width / 2 - Math.min(EDGE_X, width / 6)) / radius,
    (height / 2 - Math.min(EDGE_Y, height / 8)) / radius));
  const dot = Math.round(Math.max(MIN_DOT, Math.min(MAX_DOT, DOT * scale)));
  const font = Math.round(Math.max(11, Math.min(13, 11 * scale)));
  const cx = width / 2, cy = height / 2;
  const point = (a, r) => [cx + r * scale * Math.cos(a), cy + r * scale * Math.sin(a)];
  const at = new Map(), rows = [];
  for (const node of ordered) {
    const row = depth(node), a = angle.get(node.id), r = radiusOf(row);
    const [px, py] = point(a, r);
    const box = { node, row, x: Math.round(px - dot / 2), y: Math.round(py - dot / 2), w: dot, h: dot, px, py, a, r, label: null };
    at.set(node.id, box);
    (rows[row] ??= []).push(box);
  }
  nameSteps([...at.values()], dot, font, width, height);
  // A link down a branch leaves along its ring's radius and arrives along the next
  // one's. One between branches bows towards the middle, the more the further
  // round it goes, so it never loops out past its steps.
  const paths = edges.map(({ from, to }) => {
    const p = at.get(from.id), c = at.get(to.id);
    // One at the very centre points nowhere: its link leaves straight.
    const a0 = p.r ? p.a : c.a, turn = short(c.a - a0), a1 = a0 + turn;
    const cross = parent.get(to.id) !== from && Math.abs(turn) > 0.35;
    const pull = 1 - 0.75 * Math.abs(turn) / Math.PI, mid = (p.r + c.r) / 2;
    return { kind: edgeKind(from, to), from: from.id, to: to.id, cross,
      segs: [[p.px, p.py, c.px, c.py, ...point(a0, cross ? p.r * pull : mid), ...point(a1, cross ? c.r * pull : mid)]] };
  });
  // A faint circle for each ring, so the whole of it reads as one, however the
  // steps fall on it. Four curves make a circle.
  const round = [...new Set([...at.values()].map((b) => b.r).filter((r) => r > 0))].sort((a, b) => a - b).map((r) => {
    const R = r * scale, k = R * 0.5523;
    return { segs: [
      [cx + R, cy, cx, cy + R, cx + R, cy + k, cx + k, cy + R],
      [cx, cy + R, cx - R, cy, cx - k, cy + R, cx - R, cy + k],
      [cx - R, cy, cx, cy - R, cx - R, cy - k, cx - k, cy - R],
      [cx, cy - R, cx + R, cy, cx + k, cy - R, cx + R, cy - k],
    ], r: R, rx: R };
  });
  const sorted = rows.filter(Boolean).map((list) => list.sort((a, b) => a.x - b.x || a.y - b.y));
  return { kind: "mycelium", rows: sorted, at, needs, unblocks, lines: paths, rings: round, scale, font, size: { rowH: RING, pad: 0, dot }, width, height };
}

// ---- The timeline views.

// The dispatcher's lease is kept as a node by the hosted service; it is no step.
const isLease = (n) => n.key === "dispatcher-lease" && n.type === "ops";

// Which drawn step a timeline row belongs to: its own, or the folded group.
function targets(snapshot) {
  const out = new Map();
  for (const n of snapshot?.nodes ?? []) {
    out.set(n.id, n);
    for (const m of n.folded?.members ?? []) out.set(m, n);
  }
  return out;
}

export function duration(seconds) {
  const s = Math.max(0, seconds);
  const two = (n) => String(n).padStart(2, "0");
  if (s === 0) return "0s";
  if (s < 10) return `${s.toFixed(1)}s`;
  if (s < 60) return `${Math.floor(s)}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m${two(Math.floor(s % 60))}s`;
  if (s < 86400) return `${Math.floor(s / 3600)}h${two(Math.floor(s / 60) % 60)}m`;
  return `${Math.floor(s / 86400)}d${two(Math.floor(s / 3600) % 24)}h`;
}

// One time axis for every row. A long stretch in which nothing happened is
// folded to a narrow gap, or the bars beside it would be slivers.
export function scale(timeline, width, gapW = 14) {
  const now = Date.parse(timeline.now);
  const spans = [];
  for (const n of timeline.nodes ?? []) {
    for (const s of n.segments ?? []) {
      const a = Date.parse(s.from), b = s.to ? Date.parse(s.to) : now;
      if (b > a) spans.push([a, b]);
    }
  }
  spans.sort((a, b) => a[0] - b[0]);
  if (!spans.length) return { at: () => 0, gaps: [] };
  const merged = [[...spans[0]]];
  for (const [a, b] of spans.slice(1)) {
    const last = merged[merged.length - 1];
    if (a <= last[1]) last[1] = Math.max(last[1], b);
    else merged.push([a, b]);
  }
  const active = merged.reduce((sum, [a, b]) => sum + b - a, 0);
  let list = [];
  let [from, to] = merged[0];
  for (const [a, b] of merged.slice(1)) {
    const gap = a - to;
    if (gap > 60000 && gap > 0.15 * active) {
      list.push({ from, to }, { from: to, to: a, gap: true });
      from = a;
    }
    to = b;
  }
  list.push({ from, to });
  let gaps = list.filter((p) => p.gap).length;
  if (gaps * gapW >= width / 2) { list = [{ from: merged[0][0], to }]; gaps = 0; }
  const shown = list.reduce((sum, p) => sum + (p.gap ? 0 : p.to - p.from), 0);
  const free = Math.max(1, width - gaps * gapW);
  let x = 0;
  for (const p of list) {
    p.x = x;
    p.w = p.gap ? gapW : (free * (p.to - p.from)) / shown;
    x += p.w;
  }
  const at = (t) => {
    if (t <= list[0].from) return 0;
    const p = list.find((part) => t <= part.to);
    if (!p) return width;
    return p.to > p.from ? p.x + (p.w * (t - p.from)) / (p.to - p.from) : p.x;
  };
  return { at, gaps: list.filter((p) => p.gap).map((p) => ({ x: p.x, w: p.w, seconds: (p.to - p.from) / 1000 })) };
}

export const segmentKind = (s) => {
  if (s.kind === "queued") return "queued";
  if (s.kind === "human") return "waiting";
  if (s.run_status === "failed" || s.run_status === "cancelled") return "failed";
  return s.actor === "human" ? "person" : "agent";
};
export const SEGMENT_LOOK = {
  queued: { color: "#5c6276", label: "queued" },
  agent: { color: "#40c4a0", label: "agent run" },
  person: { color: "#78aafa", label: "person's run" },
  waiting: { color: "#fabe3c", label: "waiting on a person" },
  failed: { color: "#eb4034", label: "failed or cancelled run" },
};

// A list view's plan: lines drawn top to bottom, and the box of every step,
// with no place for one the list does not show.
function listPlan(kind, snapshot, entries, width, rowH, top) {
  const { needs, unblocks } = links(snapshot);
  const at = new Map();
  entries.forEach((entry, i) => {
    entry.index = i;
    entry.y = top + i * rowH;
    if (entry.target && !at.has(entry.target.id)) {
      at.set(entry.target.id, { node: entry.target, row: i, x: 0, y: entry.y, w: width, h: rowH });
    }
  });
  for (const n of snapshot?.nodes ?? []) if (!at.has(n.id)) at.set(n.id, { node: n, row: 0, x: 0, y: null, w: width, h: rowH });
  return { kind, list: entries, rows: [], at, needs, unblocks, size: { rowH, pad: top }, width, height: top + entries.length * rowH + 8 };
}

export function waterfallLayout(snapshot, timeline, width = 900) {
  const target = targets(snapshot);
  const label = Math.min(240, Math.max(140, Math.round(width * 0.24))), figure = 70;
  const bar = Math.max(80, width - label - figure - 24);
  const axis = scale(timeline, bar);
  const now = Date.parse(timeline.now);
  const entries = (timeline.nodes ?? []).filter((n) => !isLease(n)).map((n) => {
    const node = target.get(n.node_id);
    const segs = n.segments ?? [];
    const bars = segs.map((s) => {
      const x = axis.at(Date.parse(s.from));
      return { x, w: Math.max(2, axis.at(s.to ? Date.parse(s.to) : now) - x), kind: segmentKind(s), live: !s.to };
    });
    const end = segs.length ? (segs[segs.length - 1].to ? Date.parse(segs[segs.length - 1].to) : now) : 0;
    return {
      id: n.node_id, key: n.key, target: node, state: node?.folded ? "done" : node?.state ?? n.work_state ?? n.status,
      critical: !!n.critical, bars, time: segs.length ? duration((end - Date.parse(segs[0].from)) / 1000) : "",
    };
  });
  return { ...listPlan("waterfall", snapshot, entries, width, 30, 32), cols: { label, bar, figure }, gaps: axis.gaps };
}

const RUN_WORD = { succeeded: "run succeeded", failed: "run failed", cancelled: "run cancelled" };

// The run history, newest first: what the timeline says started and ended.
export function activityLayout(snapshot, timeline, width = 900) {
  const target = targets(snapshot);
  const all = [];
  for (const n of timeline.nodes ?? []) {
    if (isLease(n)) continue;
    const add = (when, what, kind) => all.push({ id: n.node_id, key: n.key, target: target.get(n.node_id), when: Date.parse(when), what, kind });
    for (const s of n.segments ?? []) {
      const kind = segmentKind(s);
      if (s.kind === "queued") add(s.from, "ready to claim", kind);
      else if (s.kind === "human") add(s.from, "waiting on a person", kind);
      else add(s.from, s.actor === "human" ? "a person started" : "an agent started", s.actor === "human" ? "person" : "agent");
      if (!s.to || s.kind === "queued") continue;
      const took = duration((Date.parse(s.to) - Date.parse(s.from)) / 1000);
      add(s.to, `${s.kind === "human" ? "no longer waiting" : RUN_WORD[s.run_status] ?? "run ended"} after ${took}`, kind);
    }
  }
  all.sort((a, b) => b.when - a.when || String(a.key).localeCompare(String(b.key)));
  const entries = all.slice(0, MAX_LOG);
  return { ...listPlan("activity", snapshot, entries, width, 30, 12), older: all.length - entries.length };
}

export function clock(ms) {
  const d = new Date(ms), two = (n) => String(n).padStart(2, "0");
  return `${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}:${two(d.getSeconds())}`;
}

// ---- Shared by the drawing.

// null while a timeline view has no timeline yet.
export function layoutFor(view, snapshot, timeline, size, zoom) {
  if (view === "branch") return branchLayout(snapshot, size.w, zoom);
  if (view === "mycelium") return myceliumLayout(snapshot, size.w, size.h);
  if (!timeline) return null;
  return view === "waterfall" ? waterfallLayout(snapshot, timeline, size.w) : activityLayout(snapshot, timeline, size.w);
}

// The part of a plan that touches a band of it. Mycelium is all in view.
export function seen(plan, { y, h }) {
  const hit = (from, to) => from <= y + h && to >= y;
  if (plan.list) return { rows: plan.list.filter((e) => hit(e.y, e.y + plan.size.rowH)), lines: [] };
  if (plan.kind === "mycelium") return { rows: plan.rows.flat(), lines: plan.lines };
  return { rows: plan.rows.flat().filter((b) => hit(b.y, b.y + b.h)), lines: plan.lines.filter((l) => hit(l.y1, l.y2)) };
}

// The least scroll down that shows a line: none when it is already in sight.
export function intoView(y, h, offset, view, plan) {
  let to = offset.y;
  if (y < to) to = y;
  else if (y + h > to + view.h) to = y + h - view.h;
  return { x: 0, y: Math.max(0, Math.min(to, plan.height - view.h)) };
}
