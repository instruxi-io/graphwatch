import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { mkdtempSync, mkdirSync, writeFileSync, chmodSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Panel, NO_SNAPSHOT } from "../graphwatch/panel.js";
import { tabKey } from "../graphwatch/model.js";
import { LOCATE, PROCESS, parseLocate, probeLite, startLite } from "../graphwatch/lite.js";

const ok = (stdout = "") => ({ code: 0, stdout, stderr: "" });

/** A machine with Lite running on 7717 and two graphs, one of which waits on a person. */
function machine(over = {}) {
  const calls = [];
  const world = {
    run: { pid: 10, port: 7717 },
    proc: "holds",
    health: { status: "ok" },
    tools: { graphwatch: "/bin/graphwatch", gwlite: "/bin/gwlite" },
    items: { g2: [{ type: "gate", id: "n1", node: "ship", options: ["ship"] }] },
    answer: ok('ship decided "ship"'),
    hc: [],
    saved: [],
    closed: {},
    clock: 0,
    ...over,
  };
  const host = {
    exec: async (cmd, args) => {
      if (cmd === "sh" && args[1] === LOCATE) {
        return ok(`userHome=/h\nliteHome=/h/lite\ngraphwatch=${world.tools.graphwatch}\ngwlite=${world.tools.gwlite}\n`);
      }
      if (cmd === "sh") return ok(`${world.proc}\n`);
      calls.push(args);
      if (args[0] === "graphs") return world.graphs ?? ok('[{"id":"g1","name":"A"},{"id":"g2","name":"B"}]');
      if (args[0] === "inbox") return ok(JSON.stringify(world.items[args[1]] ?? []));
      if (args[0] === "nodes") return ok('[{"id":"n1","status":"done"}]');
      return world.answer;
    },
    hc: async (args) => {
      world.hc.push(args);
      if (args[0] === "run") {
        world.run = { pid: 11, port: 7717 };
        world.proc = "holds";
        return ok('{"address":"t9"}');
      }
      return ok('{"state":"running"}');
    },
    readTextFile: async () => (world.run ? JSON.stringify(world.run) : null),
    health: async () => (world.run ? world.health : null),
    sleep: () => new Promise((done) => setImmediate(done)),
    now: () => world.clock,
    saved: () => world.saved,
    save: (list) => (world.saved = list),
    closed: () => world.closed,
    saveClosed: (map) => (world.closed = map),
  };
  const panel = new Panel(host);
  /** A person reads the question before pressing Confirm. */
  const confirm = () => {
    world.clock += 1000;
    return panel.answer();
  };
  return { world, host, calls, panel, confirm };
}

test("a pass reads the graphs, what waits, and the steps of the graph that waits", async () => {
  const { panel, calls } = machine();
  await panel.tick();
  assert.equal(panel.selected, "g2");
  assert.equal(panel.counts.g2.items.length, 1);
  assert.deepEqual(calls.map((a) => a[0]), ["graphs", "inbox", "inbox", "nodes"]);
  assert.ok(calls.every((a) => a.includes("--api-key-file") && a.includes("/h/lite/token")));
});

test("nothing is sent until the confirm, then exactly what was asked", async () => {
  const { panel, calls, confirm } = machine();
  await panel.tick();
  panel.ask(panel.counts.g2.items[0], "ship", {});
  assert.ok(!calls.some((a) => a[0] === "decide"));
  await confirm();
  assert.deepEqual(calls.find((a) => a[0] === "decide").slice(0, 4), ["decide", "g2", "n1", "ship"]);
  assert.equal(panel.confirm, null);
  assert.match(panel.message, /decided/);
});

test("a refused answer shows graphwatch's own sentence", async () => {
  const { panel, confirm } = machine({ answer: { code: 1, stdout: "", stderr: "graphwatch: you are not an arbitrator on this graph\n" } });
  await panel.tick();
  panel.ask(panel.counts.g2.items[0], "ship", {});
  await confirm();
  assert.equal(panel.errors.n1, "you are not an arbitrator on this graph");
});

test("a question that is gone, or another endpoint, takes the pending confirm with it", async () => {
  const { panel, world, calls } = machine();
  await panel.tick();
  panel.ask(panel.counts.g2.items[0], "ship", {});
  world.items.g2 = [];
  await panel.tick();
  assert.equal(panel.confirm, null);

  world.items.g2 = [{ type: "gate", id: "n1", node: "ship", options: ["ship"] }];
  await panel.tick();
  panel.ask(panel.counts.g2.items[0], "ship", {});
  await panel.setEndpoint("hosted");
  await panel.answer();
  assert.ok(!calls.some((a) => a[0] === "decide"));
});

test("saving and removing an endpoint", async () => {
  const { panel, world } = machine();
  assert.match(panel.addEndpoint({ name: "x", base: "nope" }), /base URL/);
  assert.equal(panel.addEndpoint({ name: "gw", base: "https://gw.example.com" }), "");
  assert.equal(panel.endpoint().name, "gw");
  await panel.removeEndpoint(world.saved[0].id);
  assert.equal(panel.endpoint().id, "lite");
  assert.deepEqual(world.saved, []);
});

test("with no graphwatch or a stopped Lite, no graphwatch command runs", async () => {
  for (const over of [{ tools: { graphwatch: "", gwlite: "" } }, { run: null }]) {
    const { panel, calls } = machine(over);
    await panel.tick();
    assert.deepEqual(calls, []);
  }
});

test("Lite is running only when run.json's own process answers its port", async () => {
  const running = async (over) => (await probeLite(machine(over).host, "/h/lite")).running;
  assert.equal(await running({}), true);
  assert.equal(await running({ proc: "unknown" }), true);
  assert.equal(await running({ proc: "dead" }), false);
  assert.equal(await running({ proc: "other" }), false);
  assert.equal(await running({ health: null }), false);
  assert.equal(await running({ run: null }), false);
  assert.equal(await running({ run: { pid: 1, port: 7717, instance: "a" }, health: { status: "ok", instance: "b" }, proc: "holds" }), false);
  // The right instance id does not make up for another program holding the port.
  assert.equal(await running({ run: { pid: 1, port: 7717, instance: "a" }, health: { status: "ok", instance: "a" }, proc: "other" }), false);
});

test("Start Lite starts one core with --home, and a running one is used as it is", async () => {
  const off = machine({ run: null });
  await off.panel.tick();
  await Promise.all([off.panel.startLite(), off.panel.startLite()]);
  const runs = off.world.hc.filter((a) => a[0] === "run");
  assert.equal(runs.length, 1);
  assert.deepEqual(runs[0].slice(-4), ["/bin/gwlite", "serve", "--home", "/h/lite"]);
  assert.equal(off.panel.lite.running, true);

  const on = machine();
  await startLite(on.host, { gwlite: "/bin/gwlite", liteHome: "/h/lite" });
  assert.deepEqual(on.world.hc, []);
});

test("a core that does not come up is reported with what it printed", async () => {
  const { host } = machine({ run: null });
  host.hc = async (args) => (args[0] === "get" ? ok('{"state":"finished"}') : ok(args[0] === "read" ? "port in use\n" : ""));
  await assert.rejects(startLite(host, { gwlite: "/bin/gwlite", liteHome: "/h/lite" }), /did not come up[\s\S]*port in use/);
});

test("a taken name is freed only when its program is over", async () => {
  for (const [state, expected] of [["finished", ["run", "get", "rm", "run"]], ["running", ["run", "get"]]]) {
    const { host, world } = machine({ run: null });
    const hc = host.hc;
    let taken = true;
    host.hc = async (args) => {
      if (args[0] === "get") {
        world.hc.push(args);
        if (state === "running") {
          world.run = { pid: 11, port: 7717 };
          world.proc = "holds";
        }
        return ok(JSON.stringify({ state }));
      }
      if (args[0] === "run" && taken) {
        taken = false;
        world.hc.push(args);
        return { code: 1, stdout: '{"error":{"kind":"name_taken"}}', stderr: "" };
      }
      return hc(args);
    };
    await startLite(host, { gwlite: "/bin/gwlite", liteHome: "/h/lite" });
    assert.deepEqual(world.hc.map((a) => a[0]), expected, state);
  }
});

const sent = (calls) => calls.filter((a) => a[0] === "decide");
const asked = async (over) => {
  const made = machine(over);
  await made.panel.tick();
  made.panel.ask(made.panel.counts.g2.items[0], "ship", {});
  return made;
};

test("the second click of a double click does not confirm", async () => {
  const { panel, world, calls } = await asked();
  world.clock += 200;
  await panel.answer();
  assert.deepEqual(sent(calls), []);
  assert.ok(panel.confirm, "the question is still asked");
  world.clock += 400;
  await panel.answer();
  assert.equal(sent(calls).length, 1);
});

test("Lite moved since the question was asked: nothing is sent", async () => {
  const { panel, world, calls, confirm } = await asked();
  world.run = { pid: 11, port: 40000 };
  await confirm();
  assert.deepEqual(sent(calls), []);
  assert.match(panel.errors.n1, /changed/);
});

test("Lite moved since the last pass: the live view is not opened on the old port", async () => {
  const { panel, world } = machine();
  await panel.tick();
  assert.ok((await panel.watch([])).args.argv.includes("http://127.0.0.1:7717"));
  world.run = { pid: 11, port: 40000 };
  const plan = await panel.watch([]);
  assert.ok(plan.error, "refused");
});

test("a port that accepts and never answers does not wedge the panel", async () => {
  const { panel, host, calls, confirm } = await asked();
  host.health = () => new Promise(() => {});
  await Promise.race([confirm(), new Promise((_, no) => setTimeout(no, 500, new Error("answer() hung")))]);
  assert.deepEqual(sent(calls), []);
  assert.equal(panel.busy, false);
  assert.equal(panel.lite.running, false);
});

test("another panel removed or reused the endpoint id: nothing is sent", async () => {
  const staging = { id: "e1", name: "staging", kind: "url", base: "https://staging.example", keyFile: "/h/s.key" };
  for (const now of [[], [{ ...staging, name: "prod", base: "https://prod.example" }], [{ ...staging, keyFile: "/h/other.key" }]]) {
    const { panel, world, calls, confirm } = machine({ saved: [staging] });
    await panel.setEndpoint("e1");
    await panel.tick();
    panel.ask(panel.counts.g2.items[0], "ship", {});
    world.saved = now;
    await confirm();
    assert.deepEqual(sent(calls), [], JSON.stringify(now));
    assert.match(panel.errors.n1, /changed/);
  }
});

test("the plan being answered does not switch under the person, and the question names it", async () => {
  const { panel, world } = machine();
  await panel.tick();
  const busier = [1, 2].map((i) => ({ type: "gate", id: `a${i}`, node: "ship", options: ["ship"] }));
  world.items.g1 = busier;
  await panel.tick();
  assert.equal(panel.selected, "g2", "a plan with something to answer stays, clicked or not");
  panel.ask(panel.counts.g2.items[0], "ship", {});
  assert.equal(panel.chosen, true);
  assert.match(panel.confirm.sentence, /B.*Lite \(this computer\)/);
});

test("a plan with nothing waiting still gives way to one that waits", async () => {
  const { panel, world } = machine({ items: {} });
  await panel.tick();
  assert.equal(panel.selected, "g1");
  world.items.g2 = [{ type: "gate", id: "n1", node: "ship", options: ["ship"] }];
  await panel.tick();
  assert.equal(panel.selected, "g2");
});

test("closed folders are remembered for each endpoint", async () => {
  const made = machine();
  made.panel.toggle("Clients");
  assert.ok(made.panel.closedFolders().has("Clients"));
  assert.ok(new Panel(made.host).closedFolders().has("Clients"), "a later panel has it too");
  assert.equal(new Panel(made.host, () => {}, "hosted").closedFolders().size, 0);
  made.panel.toggle("Clients");
  assert.equal(made.panel.closedFolders().size, 0);
});

// The two shell probes run for real.

test("programs are found off PATH, and on it", () => {
  const home = mkdtempSync(join(tmpdir(), "gw-home-"));
  for (const [dir, name] of [["go/bin", "graphwatch"], [".local/lib/graphwatch-lite", "gwlite"]]) {
    mkdirSync(join(home, dir), { recursive: true });
    writeFileSync(join(home, dir, name), "#!/bin/sh\n");
    chmodSync(join(home, dir, name), 0o755);
  }
  const run = (env) => parseLocate(execFileSync("sh", ["-c", LOCATE], { env: { PATH: "/usr/bin:/bin", HOME: home, ...env } }).toString());
  const found = run();
  assert.equal(found.graphwatch, join(home, "go/bin/graphwatch"));
  assert.equal(found.gwlite, join(home, ".local/lib/graphwatch-lite/gwlite"));
  if (process.platform === "linux") assert.equal(found.liteHome, join(home, ".config/graphwatch-lite"));
  assert.equal(run({ GWLITE_HOME: "/elsewhere" }).liteHome, "/elsewhere");
});

test("the process probe tells a holder of the port from another program", { skip: process.platform !== "linux" }, async () => {
  const child = spawn(process.execPath, ["-e", "const s=require('net').createServer().listen(0,'127.0.0.1',()=>console.log(s.address().port))"]);
  try {
    const port = await new Promise((done) => child.stdout.once("data", (d) => done(Number(d))));
    const probe = (pid, p) => execFileSync("sh", ["-c", PROCESS, "sh", String(pid), String(p)]).toString().trim();
    assert.equal(probe(child.pid, port), "holds");
    assert.equal(probe(child.pid, port === 1 ? 2 : 1), "other");
    assert.equal(probe(999999999, port), "dead");
  } finally {
    child.kill();
  }
});

const SNAP = {
  graph: { id: "g2", title: "B" }, epoch: 1, counts: {}, edges: [],
  nodes: [{ id: "n1", key: "ship", title: "ship", kind: "gate", state: "decide", layer: 0, order: 0, folded: null }],
  needs_you: [{ type: "gate", id: "n1", node: "ship", options: ["ship"] }],
};
/** A graph tab pinned to g2 on the same machine; `answer` for snapshot comes from world.snap. */
function graphTab(over = {}, pin = { graph: "g2", name: "B", base: "", keyFile: "" }, endpointId = "lite") {
  const made = machine({ snap: ok(JSON.stringify(SNAP)), ...over });
  const exec = made.host.exec;
  made.host.exec = async (cmd, args, opts) => {
    if (args[0] !== "snapshot") return exec(cmd, args, opts);
    made.calls.push(args);
    return made.world.snap;
  };
  const panel = new Panel(made.host, () => {}, endpointId, pin);
  const confirm = () => {
    made.world.clock += 1000;
    return panel.answer();
  };
  return { ...made, panel, confirm };
}

test("a graph tab reads one snapshot a pass and answers through the same confirm", async () => {
  const { panel, calls, world, confirm } = graphTab();
  await panel.tick();
  assert.deepEqual(calls.map((a) => a[0]), ["snapshot"]);
  assert.deepEqual(calls[0].slice(0, 3), ["snapshot", "g2", "--json"]);
  assert.equal(panel.snapshot().data.nodes.length, 1);
  panel.ask(panel.counts.g2.items[0], "ship", {});
  assert.match(panel.confirm.sentence, /Plan “B” \(g2\) on Lite/);
  await panel.answer();
  assert.ok(!calls.some((a) => a[0] === "decide"), "a second click at once is not taken");
  world.run = { pid: 10, port: 9999 };
  await confirm();
  assert.ok(!calls.some((a) => a[0] === "decide"), "Lite moved: nothing is sent");
  assert.match(panel.errors.n1, /has changed/);
  panel.ask(panel.counts.g2.items[0], "ship", {});
  await confirm();
  assert.deepEqual(calls.find((a) => a[0] === "decide").slice(0, 4), ["decide", "g2", "n1", "ship"]);
});

test("a graph tab keeps the snapshot off the panel and drops a question that is gone", async () => {
  const { panel, world } = graphTab();
  await panel.tick();
  assert.ok(!Object.values(panel).some((v) => v?.data?.nodes));
  panel.ask(panel.counts.g2.items[0], "ship", {});
  world.snap = ok(JSON.stringify({ ...SNAP, needs_you: [] }));
  await panel.tick();
  assert.equal(panel.confirm, null);
});

test("a graphwatch without snapshot is said plainly, and another failure in its own words", async () => {
  const { panel, world } = graphTab({ snap: { code: 2, stdout: "", stderr: 'graphwatch: unknown command "snapshot"\n\nusage: graphwatch <command>' } });
  await panel.tick();
  assert.equal(panel.graphsError, NO_SNAPSHOT);
  assert.equal(panel.snapshot(), null);
  world.snap = { code: 1, stdout: "", stderr: "graphwatch: no graph g2" };
  await panel.tick();
  assert.equal(panel.graphsError, "no graph g2");
});

test("a graph tab never moves to another endpoint when its own is removed or reused", async () => {
  const saved = [{ id: "e1", name: "gw", kind: "url", base: "https://other.example.com", keyFile: "" }];
  for (const list of [[], saved]) {
    const { panel, calls } = graphTab({ saved: list }, { graph: "g2", name: "B", base: "https://gw.example.com", keyFile: "" }, "e1");
    await panel.tick();
    assert.deepEqual(calls, []);
    assert.match(panel.graphsError, /removed or changed/);
  }
});

test("Open draws the plan in a tab, and a graphwatch without snapshot opens none", async () => {
  const spaces = [{ id: "s1", active: true }];
  const made = machine();
  await made.panel.tick();
  const plan = await made.panel.draw(spaces);
  assert.equal(plan.name, "tab.new");
  assert.equal(plan.args.mod, "graphwatch");
  assert.equal(plan.args.props.graph, "g2");
  assert.equal(plan.args.argv, undefined);
  made.world.answer = { code: 2, stdout: "", stderr: 'graphwatch: unknown command "snapshot"' };
  assert.deepEqual(await made.panel.draw(spaces), { error: NO_SNAPSHOT });
  assert.equal((await made.panel.watch(spaces)).args.argv[0], "/bin/graphwatch");
});

/** A graph tab whose next snapshot reads wait until the test lets them finish. */
function slowTab() {
  const made = graphTab();
  const exec = made.host.exec;
  made.waiting = [];
  made.slow = false;
  made.host.exec = (cmd, args, opts) => (args[0] === "snapshot" && made.slow
    ? new Promise((done) => {
      made.calls.push(args);
      made.waiting.push((list = SNAP.needs_you) => done(ok(JSON.stringify({ ...SNAP, needs_you: list }))));
    })
    : exec(cmd, args, opts));
  return made;
}
const settle = () => new Promise((done) => setTimeout(done, 20));
const reads = (calls) => calls.filter((a) => a[0] === "snapshot").length;

test("the clock never queues a read behind a slow one, and waits as long as it took", async () => {
  const made = slowTab();
  const { panel, world, calls } = made;
  made.slow = true;
  const first = panel.poll();
  await settle();
  panel.poll();
  world.clock = 13000;
  made.waiting.shift()();
  await settle();
  assert.equal(reads(calls), 1, "nothing was queued behind it");
  await first;
  made.slow = false;
  world.clock = 25000;
  await panel.poll();
  assert.equal(reads(calls), 1, "13 s read: not again after 12 s");
  world.clock = 26000;
  await panel.poll();
  assert.equal(reads(calls), 2);
});

test("the wait after a read is bounded", async () => {
  const made = slowTab();
  const { panel, world, calls } = made;
  made.slow = true;
  const first = panel.poll();
  await settle();
  world.clock = 300000;
  made.waiting.shift()();
  await first;
  made.slow = false;
  world.clock = 330000;
  await panel.poll();
  assert.equal(reads(calls), 2);
});

test("a read started before an answer does not list the answered card again", async () => {
  const made = slowTab();
  const { panel, calls, confirm } = made;
  await panel.tick();
  made.slow = true;
  const old = panel.tick();
  await settle();
  panel.ask(panel.counts.g2.items[0], "ship", {});
  await confirm();
  assert.deepEqual(panel.counts.g2.items, [], "an answered card goes at once");
  made.waiting.shift()();
  await settle();
  assert.deepEqual(panel.counts.g2.items, [], "the older read is dropped");
  made.waiting.shift()([]);
  await old;
  assert.equal(calls.filter((a) => a[0] === "decide").length, 1);
});

test("after a failed read nothing can be answered until one succeeds", async () => {
  const { panel, world, calls, confirm } = graphTab();
  const good = world.snap;
  await panel.tick();
  const item = panel.counts.g2.items[0];
  panel.ask(item, "ship", {});
  world.snap = { code: 1, stdout: "", stderr: "graphwatch: timeout" };
  await panel.tick();
  assert.equal(panel.confirm, null, "the pending question is dropped");
  assert.equal(panel.stale("g2"), true);
  panel.ask(item, "ship", {});
  assert.equal(panel.confirm, null);
  await confirm();
  assert.ok(!calls.some((a) => a[0] === "decide"));
  world.snap = good;
  await panel.tick();
  assert.equal(panel.stale("g2"), false);
  panel.ask(item, "ship", {});
  assert.ok(panel.confirm);
});

test("the panel's cards too are not answerable after their read failed", async () => {
  const { panel, host, calls, confirm } = machine();
  await panel.tick();
  const item = panel.counts.g2.items[0];
  panel.ask(item, "ship", {});
  const exec = host.exec;
  host.exec = async (cmd, args, opts) => (args[0] === "inbox" ? { code: 1, stdout: "", stderr: "graphwatch: timeout" } : exec(cmd, args, opts));
  await panel.tick();
  assert.equal(panel.confirm, null);
  panel.ask(item, "ship", {});
  assert.equal(panel.confirm, null);
  await confirm();
  assert.ok(!calls.some((a) => a[0] === "decide"));
});

test("Open goes to the tab already showing that graph", async () => {
  const made = machine();
  await made.panel.tick();
  const spaces = [{ id: "s1", active: true, tabs: [{ id: "t1", name: "1", active: true }, { id: "t2", name: "graph: B" }] }];
  const panes = [{ mod: "graphwatch", tab: "t2" }];
  made.host.openTabs = () => ({ [tabKey({ endpoint: "lite", base: "", keyFile: "", graph: "g2" })]: "t2" });
  assert.deepEqual(await made.panel.draw(spaces, panes), { name: "tab.select", args: { id: "t2" } });
  assert.equal((await made.panel.draw(spaces, [])).name, "tab.new", "its pane is gone");
  spaces[0].tabs[1].name = "something else";
  assert.equal((await made.panel.draw(spaces, panes)).name, "tab.new", "renamed, or another graph's");
});

test("a folded group is not asked after as a step", async () => {
  const { panel, calls } = graphTab();
  await panel.showStep("group:n1");
  assert.equal(panel.wantsStep, "");
  assert.equal(calls.filter((a) => a[0] === "nodes" && a[1] === "show").length, 0);
});

test("a graph tab asks about its plan by the name last read, not the one it was opened under", async () => {
  const { panel } = graphTab();
  await panel.tick();
  assert.equal(panel.graphs[0].name, "B");
  panel.host.exec = ((exec) => async (cmd, args, o) => (args[0] === "snapshot"
    ? ok(JSON.stringify({ graph: { id: "g2", title: "Renamed\u202e" }, nodes: [], needs_you: [] })) : exec(cmd, args, o)))(panel.host.exec);
  await panel.tick();
  assert.equal(panel.graphs[0].name, "Renamed");
});
