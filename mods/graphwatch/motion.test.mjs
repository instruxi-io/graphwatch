// node --test mods/graphwatch/
import test from "node:test";
import assert from "node:assert/strict";
import { changedSteps, reducedMotion } from "./motion.js";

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
