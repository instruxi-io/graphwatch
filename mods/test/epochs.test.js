import { test } from "node:test";
import assert from "node:assert/strict";
import { snapshotArgs, graphPlan } from "../graphwatch/model.js";
import { headerCounts } from "../graphwatch/graph-layout.js";
import { Panel } from "../graphwatch/panel.js";

test("the snapshot is asked for the epoch and the steps opened", () => {
  assert.deepEqual(snapshotArgs("g", ["--base", "b"]), ["snapshot", "g", "--json", "--base", "b"]);
  assert.deepEqual(snapshotArgs("g", [], { epoch: 3, opened: [["a", "b"], ["c"]] }),
    ["snapshot", "g", "--json", "--epoch", "3", "--open", "a,b,c"]);
  assert.deepEqual(snapshotArgs("g", [], { all: true, opened: [["a"]] }), ["snapshot", "g", "--json", "--condense", "0"]);
});

test("another epoch forgets what was opened, and folding takes back one group", () => {
  const panel = new Panel({ saved: () => [], now: () => 0 });
  panel.tick = () => Promise.resolve();
  panel.redrawAs({ open: ["a", "b"] });
  panel.redrawAs({ open: ["c"] });
  panel.redrawAs({ fold: "b" });
  assert.deepEqual(panel.drawing.opened, [["c"]]);
  panel.confirm = { graph: "g" };
  panel.redrawAs({ epoch: 2 });
  assert.deepEqual(panel.drawing, { epoch: 2, all: false, opened: [] });
  assert.equal(panel.confirm, null);
});

test("an earlier epoch counts only what it has", () => {
  const counts = headerCounts({ history: true, counts: { done: 2, not_run: 1 } });
  assert.deepEqual(counts.map((c) => `${c.count} ${c.label}`), ["2 done", "1 not run"]);
});

test("with no space on this computer there is no tab to open yet", () => {
  assert.equal(graphPlan({ endpoint: { id: "lite" }, graph: "g", name: "P" }, [{ id: "r", active: true, machine: "spark" }]), null);
});
