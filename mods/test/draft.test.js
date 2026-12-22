import test from "node:test";
import assert from "node:assert/strict";
import { Panel } from "../graphwatch/panel.js";
import { LOCATE } from "../graphwatch/lite.js";
import { planArgs, planError, parseDraft, TOO_OLD, ONLY_LITE } from "../graphwatch/draft.js";

const ok = (stdout = "") => ({ code: 0, stdout, stderr: "" });
const view = (state, over = {}) => JSON.stringify({ id: "d1", name: "Cake", state, steps: [], graph_id: "", ...over });

/** Lite on 7717 and a `gwlite plan` that only records what it is asked. */
function machine() {
  const world = { calls: [], clock: 0, kept: null, answer: () => ok(view("running")) };
  const host = {
    exec: async (cmd, args) => {
      if (cmd === "sh" && args[1] === LOCATE) return ok("userHome=/h\nliteHome=/h/lite\ngraphwatch=/b/graphwatch\ngwlite=/b/gwlite\n");
      if (cmd === "sh") return ok("holds\n");
      if (cmd === "/b/gwlite") {
        world.calls.push(args);
        return world.answer(args);
      }
      if (args[0] === "graphs") return ok('[{"id":"g1","name":"A"}]');
      return ok("[]");
    },
    hc: async () => ok(),
    readTextFile: async () => JSON.stringify({ pid: 1, port: 7717 }),
    health: async () => ({ status: "ok" }),
    sleep: () => new Promise((done) => setImmediate(done)),
    now: () => world.clock,
    saved: () => [],
    save: () => {},
    closed: () => ({}),
    saveClosed: () => {},
    savedDraft: () => world.kept,
    saveDraft: (d) => { world.kept = d; },
  };
  return { world, host, panel: new Panel(host) };
}

test("a draft is started, polled, changed and accepted", async () => {
  const { world, panel } = machine();
  await panel.tick();
  assert.equal(await panel.planStart("  "), false);
  assert.equal(world.calls.length, 0);
  assert.equal(await panel.planStart("-v bake a cake"), true);
  assert.deepEqual(world.calls[0], ["plan", "--json", "--home", "/h/lite", "start", "--", "-v bake a cake"]);
  assert.deepEqual(world.kept, { id: "d1" });
  assert.equal(await panel.planStart("again"), false, "one draft at a time");
  assert.equal(await panel.planRefine("more"), false, "not while it is planning");
  assert.equal(await panel.planAccept(""), false);
  await panel.planPoll();
  assert.equal(world.calls.length, 1, "not asked again at once");
  world.clock += 2000;
  world.answer = () => ok(view("ready", { steps: [{ key: "mix", type: "task", title: "Mix", requires: [] }] }));
  await panel.planPoll();
  assert.equal(panel.draft.view.state, "ready");
  world.clock += 2000;
  await panel.planPoll();
  assert.equal(world.calls.length, 2, "a finished draft is not polled");
  world.answer = () => ok(view("running"));
  await panel.planRefine("ice it");
  assert.deepEqual(world.calls[2].slice(4), ["refine", "--", "d1", "ice it"]);
  world.clock += 2000;
  world.answer = () => ok(view("ready"));
  await panel.planPoll();
  world.answer = () => ok(view("accepted", { graph_id: "g1" }));
  assert.equal(await panel.planAccept(" Cooking/Cakes "), true);
  assert.deepEqual(world.calls[4].slice(4), ["accept", "--folder", "Cooking/Cakes", "d1"]);
  assert.equal(panel.selected, "g1");
  assert.equal(panel.draft, null);
  assert.equal(world.kept, null);
});

test("a kept draft is read again, and one that is gone is let go", async () => {
  const { world, host } = machine();
  world.kept = { id: "d1" };
  const panel = new Panel(host);
  await panel.tick();
  world.clock += 2000;
  world.answer = () => ({ code: 1, stdout: "", stderr: 'gwlite plan: "d1" is not a plan draft\n' });
  await panel.planPoll();
  assert.equal(panel.draft, null);
  assert.equal(world.kept, null);
});

test("an older Lite says so, another endpoint drafts nothing, a failed draft can be dropped", async () => {
  const { world, panel } = machine();
  await panel.tick();
  world.answer = () => ({ code: 1, stdout: "", stderr: 'gwlite: unknown command "plan"\nusage: …\n' });
  assert.equal(await panel.planStart("x"), false);
  assert.equal(panel.draftError, TOO_OLD);
  world.answer = () => ok(view("failed", { error: "no" }));
  await panel.planStart("x");
  world.answer = () => ({ code: 1, stdout: "", stderr: "gwlite plan: nope\n" });
  assert.equal(await panel.planCancel(), true);
  await panel.setEndpoint("hosted");
  const before = world.calls.length;
  await panel.planStart("x");
  assert.equal(panel.draftError, ONLY_LITE);
  assert.equal(world.calls.length, before);
});

test("gwlite's words", () => {
  assert.deepEqual(planArgs("/l", "status", "d"), ["plan", "--json", "--home", "/l", "status", "d"]);
  assert.equal(planError({ code: 1, stderr: "gwlite plan: no model connected: add one\n" }), "no model connected: add one");
  assert.throws(() => parseDraft("nope"), /could not be read/);
});
