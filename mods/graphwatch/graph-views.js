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
// always in view.

// A stable value in [-1, 1) for an id, so the picture is the same every time.
export function seed(id) {
  let h = 0x811c9dc5;
  for (let i = 0; i < id.length; i++) h = Math.imul(h ^ id.charCodeAt(i), 0x01000193) >>> 0;
  return h / 0x80000000 - 1;
}

const TWO_PI = 2 * Math.PI;
const turn = (a) => a - TWO_PI * Math.floor(a / TWO_PI);
// The widest angle one curve of a thread covers.
const BEND = 0.5;
const RING = 96, ROOM = 84, MAX_GROWN = 2.4, MAX_STRETCH = 1.8;
const BOX = { w: 92, h: 46, dot: 26 };
// Below this scale there is no room for words.
export const LABELS_FROM = 0.55;

// Keeps neighbours on one ring `gap` apart, each as near as it can be to the
// angle it asked for. A ring is always big enough for its steps.
function relax(ring, gap) {
  if (ring.length < 2) return;
  const sorted = [...ring].sort((a, b) => a.a - b.a || String(a.node.id).localeCompare(String(b.node.id)));
  const min = Math.min(gap, TWO_PI / sorted.length);
  const out = [];
  for (const s of sorted) out.push(out.length ? Math.max(s.a, out[out.length - 1] + min) : s.a);
  // Pushing went one way only, so the whole ring is turned back by the average.
  const back = out.reduce((sum, a, i) => sum + a - sorted[i].a, 0) / out.length;
  // Pushed all the way round onto the first: shared out evenly instead.
  const even = out[out.length - 1] - out[0] > TWO_PI - min;
  sorted.forEach((s, i) => { s.a = turn((even ? out[0] + (i * TWO_PI) / out.length : out[i]) - back); });
}

export function myceliumLayout(snapshot, width = 800, height = 600) {
  const { needs, unblocks, edges } = links(snapshot);
  const byLayer = new Map();
  for (const n of inOrder(snapshot?.nodes ?? [])) push(byLayer, n.layer ?? 0, n);
  // Placed in rounds. A step on the centre's own ring is free to sit anywhere, so a
  // later round gives it the side of what waits on it.
  const place = (before) => {
  const placed = new Map(), rings = [];
  let radius = 0;
  [...byLayer.keys()].sort((a, b) => a - b).forEach((layer, d) => {
    const nodes = byLayer.get(layer);
    const fits = nodes.length > 1 ? (nodes.length * ROOM) / TWO_PI : 0;
    radius = d === 0 ? fits : Math.max(radius + RING, fits);
    const list = nodes.map((node, i) => {
      if (d === 0) return { node, a: (TWO_PI * i) / nodes.length, r: radius };
      // Towards the nearest ring it waits on: averaging every parent puts a step
      // between two far sides, a long thread away from both.
      const parents = needs.get(node.id) ?? [];
      const near = Math.max(...parents.map((p) => p.layer ?? 0));
      let sx = 0, sy = 0;
      for (const p of parents.filter((p) => (p.layer ?? 0) === near)) {
        const from = placed.get(p.id);
        // One at the very centre points nowhere.
        if (from && from.r) { sx += Math.cos(from.a); sy += Math.sin(from.a); }
      }
      if (!sx && !sy && before) {
        for (const c of unblocks.get(node.id) ?? []) {
          const to = before.get(c.id);
          if (to && to.r) { sx += Math.cos(to.a); sy += Math.sin(to.a); }
        }
      }
      // With nothing to lean towards, the ring is shared out all the way round.
      if (!sx && !sy) return { node, a: turn((TWO_PI * i) / nodes.length + seed(String(node.id)) * 0.2), r: radius };
      return { node, a: turn(Math.atan2(sy, sx) + seed(String(node.id)) * 0.2), r: radius };
    });
    if (d > 0) relax(list, ROOM / Math.max(radius, 1));
    for (const s of list) placed.set(s.node.id, s);
    rings.push(list);
  });
  return { placed, rings, radius };
  };
  // Each round starts from where the last one put things, until they agree.
  let laid = place();
  for (let i = 0; i < 2; i++) laid = place(laid.placed);
  const { rings, radius } = laid;
  // Fitted: the outer ring and its words fill the view, whatever its size. A
  // small plan is not blown up past a point.
  const scale = Math.min(MAX_GROWN, width / (2 * radius + BOX.w + 16), height / (2 * radius + 2 * BOX.h + 16));
  const w = Math.max(8, Math.round(BOX.w * scale)), h = Math.max(8, Math.round(BOX.h * scale));
  const dot = Math.max(5, Math.round(BOX.dot * scale));
  const cx = width / 2, cy = height / 2;
  // A wide view draws the circle as an oval, so the sides are not left empty.
  const stretch = Math.max(1, Math.min(MAX_STRETCH, (width - BOX.w * scale - 16) / Math.max(1, 2 * radius * scale)));
  const point = (a, r) => [cx + r * scale * stretch * Math.cos(a), cy + r * scale * Math.sin(a)];
  const at = new Map();
  const rows = rings.map((list, row) => list
    .map((s) => {
      const [px, py] = point(s.a, s.r);
      const box = { node: s.node, row, x: Math.round(px - w / 2), y: Math.round(py - dot / 2), w, h, px, py, a: s.a, r: s.r };
      at.set(s.node.id, box);
      return box;
    })
    .sort((a, b) => a.x - b.x || a.y - b.y));
  // Each thread runs outward only, turning the short way round as it goes, so it
  // follows the rings and never loops back on itself.
  const paths = edges.map(({ from, to }) => {
    const p = at.get(from.id), c = at.get(to.id);
    // One at the very centre points nowhere: its thread leaves straight.
    const a0 = p.r ? p.a : c.a, sweep = turn(c.a - a0 + Math.PI) - Math.PI;
    const along = (u) => point(a0 + sweep * u * u * (3 - 2 * u), p.r + (c.r - p.r) * u);
    const slope = (u) => {
      const h = 1e-4, from = along(u - h), to = along(u + h);
      return [(to[0] - from[0]) / (2 * h), (to[1] - from[1]) / (2 * h)];
    };
    const n = Math.max(1, Math.ceil(Math.abs(sweep) / BEND));
    const segs = Array.from({ length: n }, (_, i) => {
      const u = i / n, w = (i + 1) / n, k = 1 / (3 * n);
      const [x0, y0] = i ? along(u) : [p.px, p.py], [x1, y1] = i + 1 < n ? along(w) : [c.px, c.py];
      const d0 = slope(u), d1 = slope(w);
      return [x0, y0, x1, y1, x0 + d0[0] * k, y0 + d0[1] * k, x1 - d1[0] * k, y1 - d1[1] * k];
    });
    return { kind: edgeKind(from, to), from: from.id, to: to.id, segs };
  });
  // A faint circle for each ring, so the whole of it reads as one, however the
  // steps fall on it. Four curves make a circle.
  const round = [...new Set(rings.map((list) => list[0].r).filter((r) => r > 0))].map((r) => {
    const R = r * scale, k = R * 0.5523, W = R * stretch, K = k * stretch;
    return { segs: [
      [cx + W, cy, cx, cy + R, cx + W, cy + k, cx + K, cy + R],
      [cx, cy + R, cx - W, cy, cx - K, cy + R, cx - W, cy + k],
      [cx - W, cy, cx, cy - R, cx - W, cy - k, cx - K, cy - R],
      [cx, cy - R, cx + W, cy, cx + K, cy - R, cx + W, cy - k],
    ], r: R, rx: W };
  });
  return { kind: "mycelium", rows, at, needs, unblocks, lines: paths, rings: round, scale, size: { rowH: RING, pad: 0, dot }, width, height };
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
