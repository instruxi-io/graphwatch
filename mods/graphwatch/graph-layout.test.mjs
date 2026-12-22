// node --test mods/graphwatch/
import test from "node:test";
import assert from "node:assert/strict";
import {
  SIZE, sized, zoomed, stateLook, layout, detail, focusRow, headerCounts, nodeName, needsWord, edgeKind, onTheme, isLight, visible, minZoom,
} from "./graph-layout.js";
import { small, forty } from "./graph-samples.js";

test("marks and colours are graphwatch's", () => {
  const marks = ["done", "running", "ready", "waiting", "failed", "review", "decide", "held", "over_cap"]
    .map((s) => stateLook(s).mark).join("");
  assert.equal(marks, "●◐◎○◉◈◇◫▲");
  assert.equal(stateLook("running").color, "#fcba1e");
  assert.equal(stateLook("needs_review").mark, "◈");
  assert.equal(stateLook("some_new_state").label, "some new state");
  assert.equal(stateLook("some_new_state").mark, "○");
  assert.ok(needsWord("held") && !needsWord("running"));
});

test("each node sits at its snapshot layer and order, prerequisites above", () => {
  for (const snapshot of [small(), forty()]) {
    const plan = layout(snapshot, 1200);
    for (const n of snapshot.nodes) {
      const box = plan.at.get(n.id);
      assert.equal(box.y, n.layer * SIZE.rowH + SIZE.pad, n.id);
      assert.equal(box.node.state, n.state);
    }
    for (const row of plan.rows) {
      for (let i = 1; i < row.length; i++) {
        assert.ok(row[i].node.order > row[i - 1].node.order);
        assert.ok(row[i].x >= row[i - 1].x + row[i - 1].w, "boxes do not overlap");
      }
    }
    for (const e of plan.edges) assert.ok(e.y1 < e.y2, `${e.above} is above ${e.below}`);
    assert.equal(plan.edges.length, snapshot.edges.length);
  }
});

const bare = (id, layer, order = 0, state = "waiting") => ({ id, key: id, kind: "task", state, layer, order, folded: null });
const ids = (nodes) => nodes.map((n) => n.id).sort();

test("needs and unblocks come from from→to, whichever way the line is drawn", () => {
  // A three-step cycle as a graph-mode plan lays it out: c, b, a downwards.
  const s = {
    nodes: [bare("c", 0), bare("b", 1), bare("a", 2)],
    edges: [{ from: "b", to: "a" }, { from: "c", to: "b" }, { from: "a", to: "c" }],
  };
  const plan = layout(s, 900);
  for (const [id, needs, unblocks] of [["a", "b", "c"], ["b", "c", "a"], ["c", "a", "b"]]) {
    const d = detail(s, plan, id);
    assert.deepEqual([ids(d.needs), ids(d.unblocks)], [[needs], [unblocks]], id);
  }
  for (const e of plan.edges) assert.ok(e.y1 < e.y2, "drawn downwards");
});

test("both edges of a two-step cycle are kept and drawn apart", () => {
  const s = { nodes: [bare("a", 0), bare("b", 1)], edges: [{ from: "a", to: "b" }, { from: "b", to: "a" }] };
  const plan = layout(s, 900);
  assert.equal(plan.edges.length, 2);
  assert.notEqual(plan.edges[0].x1, plan.edges[1].x1);
  const d = detail(s, plan, "a");
  assert.deepEqual([ids(d.needs), ids(d.unblocks)], [["b"], ["b"]]);
});

// Every point of every drawn edge, against every box that is not one of its ends.
function crossings(plan) {
  const hits = [];
  for (const e of plan.edges) {
    for (const [x0, y0, x1, y1, cy = (y0 + y1) / 2] of e.segs ?? [[e.x1, e.y1, e.x2, e.y2]]) {
      for (let t = 0; t <= 1; t += 0.01) {
        const u = 1 - t;
        const x = x0 * (u * u * u + 3 * u * u * t) + x1 * (3 * u * t * t + t * t * t);
        const y = u * u * u * y0 + 3 * u * u * t * cy + 3 * u * t * t * cy + t * t * t * y1;
        for (const [id, b] of plan.at) {
          if (id !== e.above && id !== e.below && x > b.x && x < b.x + b.w && y > b.y && y < b.y + b.h) {
            hits.push(`${e.above}>${e.below} behind ${id}`);
          }
        }
      }
    }
  }
  return [...new Set(hits)];
}

test("an edge that skips a layer goes round the boxes", () => {
  const chain = { nodes: [bare("a", 0), bare("m", 1), bare("z", 2)],
    edges: [{ from: "a", to: "m" }, { from: "m", to: "z" }, { from: "a", to: "z" }] };
  for (const [s, width] of [[chain, 900], [small(), 1000], [forty(), 1000], [forty(), 500]]) {
    for (const zoom of [1, 0.5]) assert.deepEqual(crossings(layout(s, width, zoom)), []);
  }
});

test("a large plan cannot be zoomed out past what one render can draw", () => {
  const grid = (count, wide) => ({ nodes: Array.from({ length: count }, (_, i) => bare("n" + i, Math.floor(i / wide), i % wide)) });
  assert.equal(minZoom(grid(40, 7), { w: 3000, h: 2000 }), 0.5);
  assert.equal(minZoom(grid(1000, 8), { w: 1238, h: 714 }), 0.5);
  for (const view of [{ w: 1238, h: 714 }, { w: 2500, h: 1300 }]) {
    const zoom = minZoom(grid(3000, 60), view);
    const plan = layout(grid(3000, 60), view.w, zoom);
    const near = visible(plan, { x: 600, y: 600, w: view.w + 320, h: view.h + 320 });
    assert.ok(near.rows.flat().length <= 500, `${zoom}: ${near.rows.flat().length}`);
  }
  assert.ok(minZoom(grid(3000, 60), { w: 2500, h: 1300 }) > 0.5);
});

test("only what is near the view is drawn", () => {
  const nodes = [], edges = [];
  for (let i = 0; i < 1000; i++) {
    nodes.push(bare("n" + i, Math.floor(i / 8), i % 8));
    if (i >= 8) edges.push({ from: "n" + (i - 8), to: "n" + i });
  }
  const plan = layout({ nodes, edges }, 1238);
  const near = visible(plan, { x: 0, y: 4000, w: 1238, h: 714 });
  const drawn = near.rows.flat();
  assert.ok(drawn.length > 0 && drawn.length <= 120, String(drawn.length));
  assert.ok(near.edges.length > 0 && near.edges.length <= 130);
  // Everything inside the view is there.
  for (const [id, b] of plan.at) {
    if (b.y + b.h > 4000 && b.y < 4714) assert.ok(drawn.includes(b), id);
  }
});

test("a wide layer shrinks its boxes, then scrolls", () => {
  const roomy = layout(forty(), 1400), tight = layout(forty(), 500);
  assert.ok(tight.at.get("n2").w < roomy.at.get("n2").w);
  assert.equal(tight.at.get("n2").w, SIZE.minW);
  assert.ok(tight.width > 500);
  assert.equal(roomy.width, 1400);
});

test("zoom shrinks the picture between half and full size", () => {
  assert.equal(zoomed(1, 0.1), 1);
  assert.equal(zoomed(0.5, -0.1), 0.5);
  assert.equal(zoomed(1, -0.1), 0.9);
  const full = layout(forty(), 500), half = layout(forty(), 500, 0.5);
  assert.equal(half.height, full.height / 2);
  assert.equal(half.at.get("n2").w, sized(0.5).minW);
  for (const e of half.edges) assert.ok(e.y1 < e.y2);
});

test("an edge to an unknown node is left out", () => {
  const s = small();
  s.edges.push({ from: "plan", to: "nowhere" });
  assert.equal(layout(s, 900).edges.length, s.edges.length - 1);
});

test("edge kinds follow the two ends' states", () => {
  const at = (state) => ({ state });
  assert.equal(edgeKind(at("done"), at("done")), "settled");
  assert.equal(edgeKind(at("done"), at("running")), "feeding");
  assert.equal(edgeKind(at("done"), at("ready")), "released");
  assert.equal(edgeKind(at("running"), at("waiting")), "idle");
});

test("header counts keep the legend's order and zeros", () => {
  const c = headerCounts({ counts: { held: 2, done: 3, needs_review: 1, odd: 1 } });
  assert.deepEqual(c.map((x) => `${x.count} ${x.label}`),
    ["3 done", "0 running", "0 ready", "0 waiting", "0 failed", "1 review", "2 held", "1 odd"]);
  const counted = headerCounts({ ...forty(), counts: undefined });
  assert.equal(counted.find((x) => x.state === "done").count, forty().counts.done);
});

test("detail names what a step needs, unblocks and asks", () => {
  const s = small(), plan = layout(s, 900);
  const d = detail(s, plan, "signoff");
  assert.deepEqual(d.needs.map((n) => n.id), ["schema"]);
  assert.deepEqual(d.unblocks.map((n) => n.id), ["freeze"]);
  assert.deepEqual(d.items.map((i) => i.id), ["signoff"]);
  assert.deepEqual(detail(s, plan, "tests").items.map((i) => i.id), ["rv-1"]);
  assert.equal(detail(s, plan, "gone"), null);
});

test("a step is labelled by its key, a folded group by the view's label", () => {
  assert.equal(nodeName(forty().nodes[0]), "×12 setup");
  assert.equal(nodeName(small().nodes[0]), "plan-scope");
  assert.equal(nodeName({ id: "x", title: "Only a title" }), "Only a title");
  const s = forty(), plan = layout(s, 900);
  assert.equal(detail(s, plan, "group:old-1").unblocks.length, 3);
});

test("verifying and cancelled have their marks, and are counted only when present", () => {
  assert.equal(stateLook("verifying").mark + stateLook("cancelled").mark, "◌⊘");
  assert.equal(headerCounts(small()).filter((c) => c.state === "verifying" || c.state === "cancelled").length, 2);
  assert.ok(!headerCounts(forty()).some((c) => c.state === "verifying" || c.state === "held"));
});

test("it opens on the first layer with something moving", () => {
  assert.equal(focusRow(layout(small())), 1);
  assert.equal(focusRow(layout(forty())), 3);
  assert.equal(focusRow(layout({ nodes: [] })), 0);
});

test("colours darken only on a light theme", () => {
  assert.ok(isLight("#ffffff") && !isLight("#181a1f"));
  assert.equal(onTheme("#c8cede", false), "#c8cede");
  assert.ok(!isLight(onTheme("#c8cede", true)));
});
