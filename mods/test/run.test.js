import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, writeFileSync, chmodSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Panel, RUN_ONLY_LITE } from "../graphwatch/panel.js";
import { LOCATE, parseLocate } from "../graphwatch/lite.js";
import { DISPATCH, MAKE, UNDER_HOME, dispatchArgs, enforcerFit, runningOn, statusLines, startWords, importedId, WORKED, parseWorked, stopWords } from "../graphwatch/run.js";

const ok = (stdout = "") => ({ code: 0, stdout, stderr: "" });
const ID = "01a29de5-50d5-7000-8c36-7d05dd40b762";

/** Lite on 7717 with one plan, and a dispatcher that only records what it is asked. */
function machine(over = {}) {
  const world = { enforcer: "1.15.6 /e/enforcer", running: "", start: ok("ok  a: fine\ndispatching g1: pid 5\n"), dispatched: [], imports: [], made: [], clock: 0, port: 7717, ...over };
  const host = {
    exec: async (cmd, args) => {
      if (cmd === "sh" && args[1] === LOCATE) return ok(`userHome=/h\nliteHome=/h/lite\ngraphwatch=/b/graphwatch\ngwlite=/b/gwlite\nenforcer=${world.enforcer}\n`);
      if (cmd === "sh" && args[2] === "sh" && args[3] === "/e/enforcer") {
        const words = args.slice(7);
        world.dispatched.push({ base: args[4], keyFile: args[5], dir: args[6], words });
        if (words[0] === "status") return ok(words[1] ? "dispatcher: running (pid 5)\nworkers (1):\n  a  0 min  sonnet\nneeds you: 0\n" : world.running);
        if (words[0] === "stop") return ok();
        return world.start;
      }
      if (cmd === "sh" && args[1] === MAKE) {
        world.made.push(args[3]);
        return world.mkdir ?? ok();
      }
      if (cmd === "sh" && args[1] === UNDER_HOME) return args[3] === "/apps" ? ok() : { code: 1, stdout: "", stderr: "" };
      if (cmd === "sh") return ok("holds\n");
      if (cmd === "/b/gwlite") {
        world.imports.push(args);
        return world.imported ?? ok(`imported p (${ID}) hash abc\n`);
      }
      if (args[0] === "graphs") return ok('[{"id":"g1","name":"A"}]');
      return ok("[]");
    },
    hc: async () => ok(),
    readTextFile: async () => JSON.stringify({ pid: 1, port: world.port }),
    health: async () => ({ status: "ok" }),
    sleep: () => new Promise((done) => setImmediate(done)),
    now: () => world.clock,
    saved: () => [],
    save: () => {},
    closed: () => ({}),
    saveClosed: () => {},
  };
  const panel = new Panel(host);
  const starts = () => world.dispatched.filter((d) => !["status", "stop"].includes(d.words[0]));
  return { world, panel, starts };
}

test("run starts nothing until confirmed, and a second click does not confirm", async () => {
  const { world, panel, starts } = machine();
  await panel.tick();
  panel.askRun(2, "~/code");
  assert.match(panel.runAsk.sentence, /costs real money/);
  assert.match(panel.runAsk.sentence, /\/h\/code/);
  await panel.startRun();
  assert.equal(starts().length, 0);
  world.clock += 1000;
  await panel.startRun();
  assert.deepEqual(starts(), [{ base: "http://127.0.0.1:7717", keyFile: "/h/lite/token", dir: "/h/code", words: ["g1", "--workers", "2", "--attend", "--repo-root", "/h/code"] }]);
});

test("the folder is made only on confirm, and a failure starts nothing", async () => {
  const { world, panel, starts } = machine({ mkdir: { code: 1, stdout: "", stderr: "mkdir: cannot create directory '/apps': Permission denied\n" } });
  await panel.tick();
  panel.askRun(1, "/apps/x");
  assert.match(panel.runAsk.sentence, /\/apps\/x \(created if it does not exist\)/);
  assert.deepEqual(world.made, []);
  world.clock += 1000;
  await panel.startRun();
  assert.deepEqual(world.made, ["/apps/x"]);
  assert.equal(starts().length, 0);
  assert.match(panel.runError, /Could not create the folder \/apps\/x: .*Permission denied/);
  assert.equal(panel.runAsk.suggest, "~/apps/x");

  world.mkdir = undefined;
  panel.updateRun(1, panel.runAsk.suggest);
  assert.equal(panel.runError, "");
  await panel.startRun();
  assert.equal(starts()[0].dir, "/h/apps/x");
});

test("the folder script makes parents and refuses a file", () => {
  const root = mkdtempSync(join(tmpdir(), "gw-make-"));
  const run = (dir) => execFileSync("sh", ["-c", MAKE, "sh", dir], { stdio: "pipe" });
  run(join(root, "a b", "c"));
  run(join(root, "a b", "c"));
  writeFileSync(join(root, "f"), "");
  assert.throws(() => run(join(root, "f")));
});

test("a cancelled, moved or refused run", async () => {
  const { world, panel, starts } = machine({ start: { code: 2, stdout: "ok  a: fine\nfail  repo: no such repo\n", stderr: "enforcer dispatch: preflight failed, nothing started\n" } });
  await panel.tick();
  panel.askRun(1, "~/code");
  panel.cancelRun();
  world.clock += 1000;
  await panel.startRun();
  panel.askRun(1, "~/code");
  world.clock += 1000;
  world.port = 7000;
  await panel.startRun();
  assert.equal(starts().length, 0);
  assert.match(panel.runError, /moved/);
  await panel.tick();
  panel.askRun(1, "~/code");
  world.clock += 1000;
  await panel.startRun();
  assert.match(panel.runError, /no such repo/);
  assert.doesNotMatch(panel.runError, /a: fine/);
});

test("a live dispatcher on this Lite is shown and stopped", async () => {
  const { world, panel } = machine({ running: "running: g1   (x)\n" });
  await panel.tick();
  assert.equal(panel.runs.g1.server, "http://127.0.0.1:7717");
  await panel.stopRun();
  const stop = world.dispatched.find((d) => d.words[0] === "g1" && d.words.length === 1);
  assert.equal(stop.base, "http://127.0.0.1:7717");
  assert.equal(panel.runs.g1.stopping, true);
});

test("another server's dispatcher of the same name is only named, and never gets Lite's key file", async () => {
  for (const foreign of ["https://gw.example.com", "http://127.0.0.1:7000"]) {
    const { world, panel, starts } = machine({ running: `running: g1 on ${foreign}   (x)\n` });
    await panel.tick();
    assert.equal(panel.runs.g1.server, "");
    assert.equal(panel.runs.g1.other, foreign);
    await panel.stopRun();
    assert.equal(world.dispatched.some((d) => d.words.length === 1 && d.words[0] === "g1"), false);
    // It does not stand in the way of one for this Lite either.
    panel.askRun(1, "~/code");
    world.clock += 1000;
    await panel.startRun();
    assert.equal(starts().length, 1);
    assert.deepEqual([...new Set(world.dispatched.map((d) => d.base))], ["http://127.0.0.1:7717"]);
  }
  assert.equal(runningOn("running: g1 on https://a.example\nrunning: g1\n", "g1", "http://127.0.0.1:1"), "http://127.0.0.1:1");
  for (const base of ["https://gw.example.com", "http://127.0.0.1.example.com:1", "http://localhost:7717", "http://127.0.0.1:7717/x"]) {
    assert.throws(() => dispatchArgs({ enforcer: "e", base, keyFile: "/k" }, ["status"]), /not handed/, base);
  }
});

test("run is refused off Lite, and with an old or no dispatcher", async () => {
  for (const [enforcer, why] of [["", /dispatcher, 1\.15\.3/], ["1.14.1 /e/enforcer", /newest here is 1\.14\.1/]]) {
    const { world, panel } = machine({ enforcer });
    await panel.tick();
    assert.match(panel.runBlocker(), why);
    panel.askRun(1, "");
    assert.equal(panel.runAsk, null);
    assert.equal(world.dispatched.length, 0);
  }
  const { panel } = machine();
  await panel.tick();
  await panel.setEndpoint("hosted");
  assert.ok(panel.runBlocker().startsWith(RUN_ONLY_LITE));
  assert.equal(await panel.importPlan("/p.json"), false);
});

test("a new plan is imported into Lite's own directory and selected", async () => {
  const { world, panel } = machine();
  await panel.tick();
  assert.equal(await panel.importPlan("rel.json"), false);
  assert.equal(world.imports.length, 0);
  assert.equal(await panel.importPlan("~/p.json"), true);
  assert.deepEqual(world.imports[0], ["import", "/h/p.json", "--home", "/h/lite"]);
  assert.match(panel.message, /^imported p/);
  world.imported = { code: 1, stdout: "", stderr: "gwlite import: /p is not a plan document\n" };
  assert.equal(await panel.importPlan("/p"), false);
  assert.equal(panel.importError, "/p is not a plan document");
});

test("what is read from the dispatcher", () => {
  assert.equal(runningOn("running: g1   (enforcer dispatch status g1)\n", "g1", "b"), "b");
  assert.equal(runningOn("running: g10   (x)\n", "g1", "b"), "");
  assert.deepEqual(statusLines("dispatcher: running\nworkers (1):\n  a  1 min\nneeds you: 1\n  answer: ! graphwatch\ngates open (0):\n  none\n"), ["dispatcher: running", "workers (1):", "  a  1 min"]);
  assert.equal(enforcerFit("1.15.3"), true);
  assert.equal(enforcerFit("2.0.0"), true);
  assert.equal(enforcerFit("1.9.9"), false);
  assert.deepEqual(startWords("g", 1, ""), ["g", "--workers", "1", "--attend"]);
  assert.equal(importedId(`imported x (${ID}) hash a\n`), ID);
});

test("the shell hands the dispatcher the server and key, and clears what would point it elsewhere", () => {
  const dir = mkdtempSync(join(tmpdir(), "gw-run-"));
  const fake = join(dir, "enforcer");
  writeFileSync(fake, '#!/bin/sh\necho "$ENFORCER_BASE_URL $ENFORCER_API_KEY ${GRAPH_BASE_URL-unset} $(pwd) $*"\n');
  chmodSync(fake, 0o755);
  writeFileSync(join(dir, "token"), "test-key\n");
  const out = execFileSync("sh", dispatchArgs({ enforcer: fake, base: "http://127.0.0.1:1", keyFile: join(dir, "token"), dir }, ["g1", "--workers", "1"], DISPATCH),
    { env: { ...process.env, GRAPH_BASE_URL: "https://other.example" }, encoding: "utf8" });
  assert.equal(out, `http://127.0.0.1:1 test-key unset ${dir} dispatch g1 --workers 1\n`);
});

test("the newest dispatcher installed is the one found", () => {
  const home = mkdtempSync(join(tmpdir(), "gw-find-"));
  for (const v of ["1.9.0", "1.15.6", "1.15.10"]) {
    const root = join(home, ".claude/plugins/cache/instruxi/enforcer", v);
    mkdirSync(join(root, "bin"), { recursive: true });
    writeFileSync(join(root, "package.json"), `{\n  "name": "e",\n  "version": "${v}"\n}\n`);
    writeFileSync(join(root, "bin/enforcer"), "#!/bin/sh\n");
    chmodSync(join(root, "bin/enforcer"), 0o755);
  }
  const found = parseLocate(execFileSync("sh", ["-c", LOCATE], { env: { HOME: home, PATH: "/usr/bin:/bin" }, encoding: "utf8" }));
  assert.match(found.enforcer, /^1\.15\.10 .*1\.15\.10\/bin\/enforcer$/);
});

test("a graph tab sees its plan's dispatcher, started by slug, and starts no second one", async () => {
  const { world, panel, starts } = machine();
  const exec = panel.host.exec;
  panel.host.exec = async (cmd, args, opts) => {
    if (args[0] === "graphs") return ok('[{"id":"g1","slug":"a-plan","name":"A"}]');
    if (args[0] === "snapshot") return ok('{"graph":{"id":"g1","title":"A"},"nodes":[],"needs_you":[]}');
    return exec(cmd, args, opts);
  };
  const tab = new Panel(panel.host, () => {}, "lite", { endpoint: "lite", base: "", keyFile: "", graph: "g1", name: "A" });
  await tab.tick();
  tab.askRun(1, "~/code");
  assert.match(tab.runAsk.sentence, /costs real money/);
  // Started in a terminal between the question and the confirm.
  world.running = "running: a-plan on http://127.0.0.1:7717   (x)\n";
  world.clock += 1000;
  await tab.startRun();
  assert.equal(starts().length, 0);
  assert.match(tab.runError, /already running/);
  world.clock += 60000;
  await tab.tick();
  assert.equal(tab.runs.g1.server, "http://127.0.0.1:7717");
  await tab.stopRun();
  // The stop script is given the name alone.
  assert.deepEqual(world.dispatched.at(-1).words, ["a-plan"]);
});

test("there is no default folder: nothing starts until one is given", async () => {
  const { world, panel, starts } = machine();
  await panel.tick();
  panel.askRun(1, "");
  assert.match(panel.runAsk.why, /no default/);
  world.clock += 1000;
  await panel.startRun();
  assert.equal(starts().length, 0);
  assert.match(panel.runError, /no default/);
  panel.updateRun(2, "code");
  assert.match(panel.runAsk.why, /absolute/);
  panel.updateRun(2, "~/code");
  assert.equal(panel.runAsk.why, "");
  await panel.startRun();
  assert.deepEqual(starts()[0].words, ["g1", "--workers", "2", "--attend", "--repo-root", "/h/code"]);
});

/** A machine whose gwlite previews and does a reset of epoch 3. */
function looping(over) {
  const made = machine(over);
  const resets = [];
  const exec = made.panel.host.exec;
  made.panel.host.exec = async (cmd, args, opts) => {
    if (cmd !== "/b/gwlite" || args[0] !== "reset") return exec(cmd, args, opts);
    resets.push(args);
    if (args.includes("--confirm-epoch")) return ok('{"state":"reset","epoch":"4"}');
    return ok(JSON.stringify({ state: "preview", epoch: "3", would: { epoch: 4, nodes_reset: 6, runs_cancelled: 0, needs_force: Boolean(made.world.busy), lost: [{ key: "taste", detail: "waits for a decision" }] } }));
  };
  return { ...made, resets };
}

test("a new epoch is previewed, confirmed, and can be run at once", async () => {
  const { world, panel, starts, resets } = looping();
  await panel.tick();
  await panel.askEpoch();
  assert.match(panel.epochAsk.sentence, /Start epoch 4 .*6 steps go back to unrun. Epoch 3 and its runs stay/);
  assert.deepEqual(panel.epochAsk.lost, ["taste: waits for a decision"]);
  await panel.startEpoch(); // too soon: a double click
  assert.equal(resets.length, 1);
  world.clock += 1000;
  await panel.startEpoch({ run: true, workers: 1, folder: "" });
  assert.equal(resets.length, 1, "no epoch for a run that cannot follow");
  await panel.startEpoch({ run: true, workers: 2, folder: "~/code" });
  assert.deepEqual(resets[1], ["reset", "g1", "--json", "--confirm-epoch", "3", "--home", "/h/lite"]);
  assert.deepEqual(starts().map((d) => d.words), [["g1", "--workers", "2", "--attend", "--repo-root", "/h/code"]]);
  assert.equal(panel.epochAsk, null);
  assert.ok(!resets.some((a) => a.includes("--force")));
});

test("no new epoch over a live dispatcher or running work", async () => {
  const live = looping({ running: "running: g1   (x)\n" });
  await live.panel.tick();
  await live.panel.askEpoch();
  assert.match(live.panel.runError, /Stop it first/);
  assert.equal(live.resets.length, 0);
  const busy = looping({ busy: true });
  await busy.panel.tick();
  await busy.panel.askEpoch();
  assert.equal(busy.panel.epochAsk, null);
  assert.match(busy.panel.runError, /still running/);
});

test("the chosen step's details are read by id", async () => {
  const { panel } = machine();
  const exec = panel.host.exec;
  const asked = [];
  panel.host.exec = async (cmd, args, opts) => {
    if (args[0] !== "nodes" || args[1] !== "show") return exec(cmd, args, opts);
    asked.push(args.slice(0, 4));
    return ok('{"node":{"description":"d"},"runs":[]}');
  };
  await panel.tick();
  await panel.showStep("n1");
  assert.deepEqual(asked[0], ["nodes", "show", "g1", "n1"]);
  assert.equal(panel.step.node.description, "d");
  await panel.showStep("");
  assert.equal(panel.step, null);
});

test("the question does not claim the folder is where every step works", async () => {
  const { panel } = machine();
  await panel.tick();
  panel.askRun(1, "~/code");
  assert.match(panel.runAsk.sentence, /repo checked out in \/h\/code .* scratch folder under ~\/\.config\/enforcer\/dispatch/);
  assert.doesNotMatch(panel.runAsk.sentence, /change files under/);
});

test("where a step was worked is read from the dispatcher's log, the latest launch winning", () => {
  const home = mkdtempSync(join(tmpdir(), "worked-"));
  const dir = join(home, "dispatch", "g1@127.0.0.1-7717");
  mkdirSync(dir, { recursive: true });
  const launch = (ts, key, cwd, note) => JSON.stringify({ ts, event: "launch", key, msg: `launch ${key} pid=1 harness=claude model=m mode=cold session=s cwd=${cwd} (${note}) log=/l autocompact=auto` });
  writeFileSync(join(dir, "dispatcher.jsonl"), [
    launch("2026-01-01T00:00:00Z", "a", "/s/work/a", "scratch dir (no data.repo)"),
    launch("2026-01-02T00:00:00Z", "a", "/h/code/r-12345678-a", "added off origin/main"),
    launch("2026-01-01T00:00:00Z", "b", "/s/work/b", "scratch dir (no checkout of r under /h/code)"),
    '{"event":"launch"', "",
  ].join("\n"));
  const out = execFileSync("sh", ["-c", WORKED, "sh", "g1", "", "7717"], { env: { PATH: process.env.PATH, ENFORCER_CONFIG_HOME: home } }).toString();
  assert.deepEqual(parseWorked(out), { a: { cwd: "/h/code/r-12345678-a", scratch: false }, b: { cwd: "/s/work/b", scratch: true } });
});

test("Stop says it lets the running step finish, plural with more than one worker", () => {
  assert.equal(stopWords(["workers (1):", "  a  1 min  m"]).label, "Stop after this step");
  assert.equal(stopWords([]).label, "Stop after this step");
  assert.deepEqual(stopWords(["workers (2):"]), { label: "Stop after these steps", waiting: "Finishing these steps. Nothing new will start." });
});
