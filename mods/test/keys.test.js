import test from "node:test";
import assert from "node:assert/strict";
import { directory, listKey } from "../graphwatch/model.js";
import { layout, stepTo } from "../graphwatch/graph-layout.js";

const graphs = [
  { id: "a", name: "Alpha", folder: "Work" },
  { id: "b", name: "Beta", folder: "" },
];
const tree = (closed = []) => directory(graphs, {}, new Set(closed), "");

test("arrows move through the tree and fold it", () => {
  assert.deepEqual(listKey(tree(), "f:Work", "down"), { cursor: "g:a", index: 1, act: "select", id: "a" });
  assert.equal(listKey(tree(), "g:a", "left").cursor, "f:Work");
  assert.equal(listKey(tree(), "f:Work", "left").act, "toggle");
  assert.equal(listKey(tree(["Work"]), "f:Work", "right").act, "toggle");
  assert.equal(listKey(tree(), "f:Work", "right").cursor, "g:a");
  assert.equal(listKey(tree(), "f:Work", "up").cursor, "f:Work");
  assert.equal(listKey(tree(), "g:b", "down").cursor, "g:b");
  assert.equal(listKey(tree(), "g:", "down").cursor, "f:Work");
});

test("Enter opens a graph and folds a folder, and nothing else acts", () => {
  assert.equal(listKey(tree(), "g:b", "enter").act, "open");
  assert.equal(listKey(tree(), "f:Work", "enter").act, "toggle");
  for (const key of ["space", "r", "y", "a"]) assert.equal(listKey(tree(), "g:b", key).act, undefined);
});

test("arrows move between steps", () => {
  const plan = layout({
    nodes: [
      { id: "a", layer: 0, order: 0, state: "done" },
      { id: "b", layer: 1, order: 0, state: "waiting" },
      { id: "c", layer: 1, order: 1, state: "ready" },
    ],
    edges: [],
  });
  assert.equal(stepTo(plan, null, "down"), "c");
  assert.equal(stepTo(plan, "b", "right"), "c");
  assert.equal(stepTo(plan, "c", "right"), "c");
  assert.equal(stepTo(plan, "c", "up"), "a");
  assert.equal(stepTo(plan, "a", "up"), "a");
  assert.equal(stepTo(plan, "a", "enter"), null);
});
