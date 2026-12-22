// node --test mods/graphwatch/
import test from "node:test";
import assert from "node:assert/strict";
import {
  SIZE, sized, zoomed, stateLook, layout, detail, focusRow, headerCounts, nodeName, needsWord, edgeKind, onTheme, isLight,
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

test("an edge is drawn the same whichever end is from", () => {
  const s = small();
  const flipped = { ...s, edges: s.edges.map((e) => ({ from: e.to, to: e.from })) };
  assert.deepEqual(layout(flipped, 900).edges, layout(s, 900).edges);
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
