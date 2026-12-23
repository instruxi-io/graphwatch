import test from "node:test";
import assert from "node:assert/strict";
import { small, forty } from "./graph-samples.js";
import { VIEWS, viewId, wantsTimeline, branchLayout, myceliumLayout, waterfallLayout, activityLayout, intoView, scale } from "./graph-views.js";

const at = (min) => new Date(Date.UTC(2026, 0, 1, 10, min)).toISOString();
const timeline = () => ({
  now: at(600),
  nodes: [
    { node_id: "plan", key: "plan-scope", segments: [{ kind: "work", actor: "agent", run_status: "succeeded", from: at(0), to: at(5) }] },
    { node_id: "api", key: "api-routes", segments: [
      { kind: "queued", from: at(5), to: at(6) },
      { kind: "work", actor: "agent", run_status: "failed", from: at(6), to: at(8) },
      { kind: "work", actor: "agent", from: at(599), to: null }] },
    { node_id: "lease", key: "dispatcher-lease", type: "ops", segments: [] },
  ],
});

test("the views offered, and which need the timeline", () => {
  assert.deepEqual(VIEWS.map((v) => v.id), ["layers", "branch", "waterfall", "mycelium", "activity"]);
  assert.equal(viewId("nonsense"), "layers");
  assert.deepEqual(VIEWS.filter((v) => wantsTimeline(v.id)).map((v) => v.id), ["waterfall", "activity"]);
});

test("branch is a line a step, as wide as the view, with rails downward", () => {
  const plan = branchLayout(small(), 900);
  assert.equal(plan.rows.length, small().nodes.length);
  assert.equal(plan.width, 900);
  assert.ok(branchLayout(small(), 300).width >= 300);
  for (const [box] of plan.rows) assert.ok(box.x === 0 && box.dot < box.text);
  for (const line of plan.lines) assert.ok(line.y2 >= line.y1);
});

test("mycelium fits the whole circle in any view", () => {
  for (const [w, h] of [[900, 600], [300, 250], [1600, 400]]) {
    for (const snapshot of [small(), forty()]) {
      const plan = myceliumLayout(snapshot, w, h);
      assert.equal(plan.width, w);
      assert.equal(plan.height, h);
      for (const b of plan.rows.flat()) {
        assert.ok(b.px > 0 && b.px < w && b.py > 0 && b.py < h, `${w}x${h} ${b.node.id}`);
      }
      for (const ring of plan.rings) assert.ok(2 * ring.r < w && 2 * ring.r < h);
    }
  }
});

test("waterfall has a row a step, without the lease, and folds idle time", () => {
  const plan = waterfallLayout(small(), timeline(), 900);
  assert.deepEqual(plan.list.map((e) => e.key), ["plan-scope", "api-routes"]);
  assert.deepEqual(plan.list[1].bars.map((b) => b.kind), ["queued", "failed", "agent"]);
  assert.equal(plan.gaps.length, 1);
  assert.equal(plan.at.get("plan").y, plan.list[0].y);
  assert.equal(plan.at.get("ship").y, null);
  assert.equal(scale({ now: at(0), nodes: [] }, 100).at(5), 0);
});

test("activity lists what started and ended, newest first", () => {
  const plan = activityLayout(small(), timeline(), 900);
  assert.equal(plan.list[0].what, "an agent started");
  assert.ok(plan.list.some((e) => e.what === "run failed after 2m00s"));
  const when = plan.list.map((e) => e.when);
  assert.deepEqual(when, [...when].sort((a, b) => b - a));
});

test("a line in sight is not scrolled to", () => {
  const plan = { height: 1000 }, view = { h: 200 };
  assert.deepEqual(intoView(150, 30, { x: 0, y: 100 }, view, plan), { x: 0, y: 100 });
  assert.deepEqual(intoView(50, 30, { x: 0, y: 100 }, view, plan), { x: 0, y: 50 });
  assert.deepEqual(intoView(400, 30, { x: 0, y: 100 }, view, plan), { x: 0, y: 230 });
});

test("steps on one ring of the circle never sit on each other", () => {
  const nodes = [{ id: "r", key: "r", state: "done", layer: 0, order: 0 }];
  const edges = [];
  for (let i = 0; i < 30; i++) {
    nodes.push({ id: "c" + i, key: "c" + i, state: "waiting", layer: 1 + (i >= 3), order: i });
    edges.push({ from: i < 3 ? "r" : "c" + (i % 3), to: "c" + i });
  }
  const plan = myceliumLayout({ nodes, edges }, 1600, 1200);
  for (const ring of plan.rows) {
    for (const [i, a] of ring.entries()) {
      for (const b of ring.slice(i + 1)) assert.ok(Math.hypot(a.px - b.px, a.py - b.py) > plan.size.dot, `${a.node.id} ${b.node.id}`);
    }
  }
});

test("mycelium threads only go outward and turn the short way", () => {
  const plan = myceliumLayout(forty(), 1600, 1200);
  const stretch = plan.rings.length ? plan.rings[0].rx / plan.rings[0].r : 1;
  const radius = (x, y) => Math.hypot((x - 800) / stretch, y - 600);
  for (const line of plan.lines) {
    let last = -1;
    for (const [x0, y0, x1, y1] of line.segs) {
      assert.ok(radius(x1, y1) >= radius(x0, y0) - 1e-6 && radius(x0, y0) >= last - 1e-6, line.to);
      last = radius(x0, y0);
    }
    assert.ok(line.segs.length <= Math.ceil(Math.PI / 0.5));
  }
});

test("a step sits by the parent on the ring before, not between two far sides", () => {
  const n = (id, layer, order) => ({ id, key: id, state: "waiting", layer, order });
  const nodes = [n("a", 0, 0), n("left", 1, 0), n("right", 1, 1), n("deep", 2, 0), n("end", 3, 0)];
  const edges = [["a", "left"], ["a", "right"], ["right", "deep"], ["left", "end"], ["deep", "end"]].map(([from, to]) => ({ from, to }));
  const { at } = myceliumLayout({ nodes, edges }, 900, 900);
  const gap = Math.abs(Math.atan2(Math.sin(at.get("end").a - at.get("deep").a), Math.cos(at.get("end").a - at.get("deep").a)));
  assert.ok(gap < 0.5, String(gap));
});

test("a step with nothing but the centre before it sits on the side of what waits on it", () => {
  const n = (id, layer, order) => ({ id, key: id, state: "waiting", layer, order });
  const nodes = [n("a", 0, 0), n("main", 1, 0), n("spare", 1, 1), n("aside", 1, 2), n("next", 2, 0), n("end", 3, 0)];
  const edges = [["a", "main"], ["a", "spare"], ["a", "aside"], ["main", "next"], ["next", "end"], ["aside", "end"]].map(([from, to]) => ({ from, to }));
  const { at } = myceliumLayout({ nodes, edges }, 900, 900);
  const d = at.get("aside").a - at.get("end").a;
  assert.ok(Math.abs(Math.atan2(Math.sin(d), Math.cos(d))) < 1.3, String(d));
});

// Ten long branches, each also joined to another: the shape that used to hang to one side.
const lattice = () => {
  const nodes = [{ id: "r", key: "r", state: "done", layer: 0, order: 0 }], edges = [];
  for (let layer = 1; layer <= 20; layer++) {
    for (let i = 0; i < 10; i++) {
      nodes.push({ id: `${layer}-${i}`, key: `s${layer}-${i}`, state: "waiting", layer, order: i });
      for (const p of layer > 1 ? [i, (i + 3) % 10] : ["r"]) edges.push({ from: p === "r" ? "r" : `${layer - 1}-${p}`, to: `${layer}-${i}` });
    }
  }
  return { nodes, edges };
};

test("mycelium fills its circle and does not hang to one side", () => {
  const { at } = myceliumLayout(lattice(), 1600, 1000);
  const boxes = [...at.values()];
  const off = Math.hypot(boxes.reduce((s, b) => s + b.px - 800, 0), boxes.reduce((s, b) => s + b.py - 500, 0)) / boxes.length;
  assert.ok(off < 20, String(off));
});

test("mycelium's links down a branch follow the radius", () => {
  const { lines } = myceliumLayout(lattice(), 1600, 1000);
  for (const { cross, from, segs: [[x0, y0, x1, y1]] } of lines) {
    if (!cross && from !== "r") {
      const turn = Math.atan2(y1 - 500, x1 - 800) - Math.atan2(y0 - 500, x0 - 800);
      assert.ok(Math.abs(Math.atan2(Math.sin(turn), Math.cos(turn))) <= 0.35, from);
    }
  }
});

test("mycelium's names cover neither a step nor each other", () => {
  for (const snapshot of [small(), forty(), lattice()]) {
    const { at, size } = myceliumLayout(snapshot, 1600, 1000);
    const named = [...at.values()].filter((b) => b.label);
    assert.ok(named.length > 5);
    const hit = (a, b) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
    for (const [i, { label }] of named.entries()) {
      assert.ok(!named.slice(i + 1).some((o) => hit(label, o.label)));
      assert.ok(![...at.values()].some((o) => hit(label, { x: o.px - size.dot / 2, y: o.py - size.dot / 2, w: size.dot, h: size.dot })));
    }
  }
});
