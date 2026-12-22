// node --test mods/graphwatch/
import test from "node:test";
import assert from "node:assert/strict";
import { along, layerCurve, lineCurve, chase, changedSteps, reducedMotion } from "./motion.js";

test("points run evenly along an edge, from its start to its end", () => {
  const dots = along([[0, 0, 0, 100]], layerCurve, 20);
  assert.deepEqual(dots.map(([, y]) => Math.round(y)), [10, 30, 50, 70, 90]);
  assert.equal(along([[0, 0, 1000, 0]], lineCurve, 10, 6).length, 6);
});

test("the light moves one dot down the edge each frame", () => {
  for (let i = 0; i < 4; i++) assert.equal(chase(i).indexOf("●"), i);
  assert.equal(chase(0)[1], "•");
});

test("only steps whose state changed are marked", () => {
  const at = (...states) => ({ nodes: states.map((state, i) => ({ id: "n" + i, state })) });
  assert.deepEqual(changedSteps(at("ready", "done"), at("running", "done", "ready")), ["n0"]);
  assert.deepEqual(changedSteps(null, at("done")), []);
});

test("less movement is asked for only when the system says so", async () => {
  const system = (out) => async () => ({ code: 0, stdout: out });
  assert.equal(await reducedMotion(system("false\n")), true);
  assert.equal(await reducedMotion(system("true\n")), false);
  assert.equal(await reducedMotion(async () => { throw new Error("no gsettings"); }), false);
});
