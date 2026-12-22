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
  assert.ok(plan.width <= 900 && branchLayout(small(), 300).width >= 300);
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
