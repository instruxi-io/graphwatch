import { execFileSync } from "node:child_process";
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import * as m from "../graphwatch/model.js";

const gate = { type: "gate", id: "n1", node: "ship_gate", title: "Ship it?", options: ["ship", "hold"] };
const overCap = { type: "review", id: "node_over_cap:n2", item_kind: "node_over_cap", node: "capped", actions: ["continue", "split"] };

test("endpoints: the built-in two, then the usable saved ones", () => {
  assert.deepEqual(m.endpoints().map((e) => e.id), ["lite", "hosted"]);
  const saved = [{ id: "e1", name: "gw", base: "https://gw.example.com" }, { id: "e2", name: "", base: "x" }, null];
  assert.deepEqual(m.endpoints(saved).map((e) => e.id), ["lite", "hosted", "e1"]);
  assert.equal(m.newEndpoint(saved, { name: " b ", base: "http://h:1/api/", keyFile: "" }).id, "e3");
  assert.equal(m.newEndpoint([], { name: "b", base: "http://h:1/api/" }).base, "http://h:1/api");
});

test("endpoint input that is not usable says why", () => {
  assert.match(m.endpointError({ name: "", base: "https://x" }), /name/);
  for (const base of ["", "gw.example.com", "file:///x", "https://user:pw@gw.example.com", "https://x?a=1", "--base"]) {
    assert.match(m.endpointError({ name: "a", base }), /base URL/, base);
  }
  assert.match(m.endpointError({ name: "a", base: "https://x", keyFile: "key" }), /absolute/);
  assert.equal(m.endpointError({ name: "a", base: "https://x", keyFile: "~/key" }), "");
});

const ctx = { lite: { running: true, port: 7717 }, liteHome: "/h/lite", userHome: "/h" };

test("flags: Lite follows run.json's port, hosted leaves the choice to graphwatch", () => {
  const [lite, hosted] = m.endpoints();
  assert.deepEqual(m.endpointFlags(lite, ctx).flags, ["--base", "http://127.0.0.1:7717", "--api-key-file", "/h/lite/token"]);
  assert.match(m.endpointFlags(lite, { ...ctx, lite: { running: false, reason: "stopped" } }).error, /stopped/);
  assert.deepEqual(m.endpointFlags(hosted, ctx).flags, []);
  assert.deepEqual(m.endpointFlags({ base: "https://gw", keyFile: "~/k" }, ctx).flags, ["--base", "https://gw", "--api-key-file", "/h/k"]);
});

test("Lite's key file is only offered to the port Lite runs on", () => {
  const own = { kind: "url", base: "http://127.0.0.1:7717", keyFile: "/h/lite/token" };
  assert.ok(m.endpointFlags(own, ctx).flags);
  for (const e of [{ ...own, base: "http://127.0.0.1:7718" }, { ...own, base: "https://gw.example.com" }, { ...own, base: "" }]) {
    assert.match(m.endpointFlags(e, ctx).error, /only sent to the port/);
  }
  assert.ok(m.endpointFlags(own, { ...ctx, lite: { running: false } }).error);
});

test("a value that graphwatch would read as a flag is refused", () => {
  assert.throws(() => m.word("--base=http://elsewhere"), /refusing/);
  assert.throws(() => m.answerPlan("g", { ...gate, options: ["--base=http://x"] }, "--base=http://x"), /refusing/);
  assert.throws(() => m.inboxArgs("-g", []), /refusing/);
});

test("answers: the item's own buttons, and the words graphwatch is run with", () => {
  assert.deepEqual(m.itemView(gate).buttons, ["ship", "hold"]);
  const plan = m.answerPlan("g", gate, "ship", { note: "-ok" });
  assert.deepEqual(plan.args, ["decide", "g", "n1", "ship", "--note=-ok"]);
  assert.match(plan.sentence, /ship.*ship_gate/);

  assert.deepEqual(m.itemView(overCap).fields.map((f) => f.name), ["max_turns", "max_usd", "note"]);
  assert.deepEqual(
    m.answerPlan("g", overCap, "continue", { max_turns: "5", max_usd: "" }).args,
    ["resolve", "g", "node_over_cap:n2", "continue", "--max-turns=5"],
  );
  // a figure typed for continue is not sent with another word
  assert.deepEqual(m.answerPlan("g", overCap, "split", { max_turns: "5" }).args, ["resolve", "g", "node_over_cap:n2", "split"]);
  assert.throws(() => m.answerPlan("g", overCap, "approve"), /not offered/);
});

test("a gate with no options takes a typed decision, and says any answer may proceed", () => {
  const free = { type: "gate", id: "n3", node: "ask" };
  assert.deepEqual(m.itemView(free).buttons, ["decide"]);
  assert.throws(() => m.answerPlan("g", free, "decide", {}), /Type the decision/);
  const plan = m.answerPlan("g", free, "decide", { decision: "no" });
  assert.deepEqual(plan.args, ["decide", "g", "n3", "no"]);
  assert.match(plan.sentence, /any answer lets the work go on/);
});

test("an item with nothing to press says why", () => {
  for (const item of [
    { type: "review", id: "a", item_kind: "new_kind" },
    { type: "review", id: "b", item_kind: "verdict_pending", actions: [] },
    { type: "held", id: "c", node: "n" },
  ]) {
    const view = m.itemView(item);
    assert.deepEqual([view.buttons, view.fields], [[], []]);
    assert.ok(view.none);
    assert.ok(view.title);
  }
});

test("step counts follow graphwatch's order of status, work_state and held", () => {
  const nodes = [
    { id: "1", status: "done", work_state: "finished" },
    { id: "2", status: "failed", work_state: "looking_for_work" },
    { id: "3", status: "active", work_state: "looking_for_work" },
    { id: "4", type: "gate", status: "active", work_state: "looking_for_work" },
    { id: "5", type: "gate", status: "blocked", work_state: "not_yet_available" },
    { id: "6", status: "active" },
  ];
  assert.deepEqual(
    m.stepCounts(nodes, [{ id: "5", held_why: "gate_held" }]).map((c) => `${c.n} ${c.label}`),
    ["1 done", "1 ready", "1 failed", "1 decide", "1 held", "1 other step"],
  );
});

test("lists: waiting graphs first, the selected and the stalest read next", () => {
  const graphs = ["a", "b", "c", "d", "e", "f", "g"].map((id) => ({ id, name: id }));
  const counts = { b: { at: 5, items: [{}] }, c: { at: 1, items: [] } };
  assert.equal(m.sortGraphs(graphs, counts)[0].id, "b");
  assert.deepEqual(m.dueGraphs(graphs, counts, "b", 3), ["b", "a", "d", "e"]);
  assert.deepEqual(m.totals(graphs, counts), { needs: 1, read: 2, of: 7 });
  assert.equal(m.graphLabel({ id: "1", name: "n", slug: "s" }, [{ id: "1", name: "n" }, { id: "2", name: "n" }]), "n (s)");
  assert.deepEqual(m.parseGraphs('[{"id":"1","slug":"s"},{"id":"2","archived_at":"x"}]'), [{ id: "1", slug: "s", name: "s", folder: "" }]);
});

test("a terminal with local paths never opens on another machine", () => {
  const argv = ["graphwatch", "--graph", "g"];
  assert.equal(m.openPlan(argv, [{ id: "s", active: true, machine: null }]).name, "terminal.open");
  const remote = { id: "r", active: true, machine: "vps" };
  assert.deepEqual(m.openPlan(argv, [remote, { id: "s", machine: null }]).args.space, "s");
  assert.deepEqual(m.openPlan(argv, [remote]), { name: "space.new", args: { machine: "", argv, name: "graphwatch" } });
});

test("a panel nobody can see is not read", () => {
  const spaces = [{ active: true, tabs: [{ id: "t1", active: true }, { id: "t2" }] }];
  const pane = (tab) => [{ mod: "graphwatch", tab }];
  assert.equal(m.shown({ window: { visible: false }, panes: [], spaces }), false);
  // A hidden window still gets its first read, and no more until it is seen.
  assert.equal(m.mayRead(false, false), true);
  assert.equal(m.mayRead(false, true), false);
  assert.equal(m.mayRead(true, true), true);
  assert.equal(m.shown({ window: null, panes: pane("t2"), spaces }), false);
  assert.equal(m.shown({ window: null, panes: pane("t1"), spaces }), true);
  assert.equal(m.shown({ window: null, overlay: "o", panes: pane("t2"), spaces }), true);
  assert.equal(m.shown({ window: null, panes: [], spaces }), true);
});

test("mod.json's palette entries name app commands with their arguments", () => {
  const mod = JSON.parse(readFileSync(new URL("../graphwatch/mod.json", import.meta.url)));
  assert.deepEqual(mod.palette.map((p) => p.command), ["mod.open", "pane.split"]);
});

test("Lite's key is guarded however its path is spelled, and only 127.0.0.1 gets it", () => {
  const at = { lite: { running: true, port: 7717 }, liteHome: "/h/.config/graphwatch-lite", userHome: "/h" };
  for (const keyFile of ["~/.config//graphwatch-lite/token", "~/.config/./graphwatch-lite/token", "/h/.config/x/../graphwatch-lite/token", "//h/.config/graphwatch-lite/token"]) {
    assert.ok(m.endpointFlags({ base: "https://elsewhere.example", keyFile }, at).error, keyFile);
    assert.deepEqual(m.endpointFlags({ base: "http://127.0.0.1:7717", keyFile }, at).flags.slice(-1), ["/h/.config/graphwatch-lite/token"], keyFile);
  }
  for (const base of ["http://localhost:7717", "http://[::1]:7717"]) {
    assert.ok(m.endpointFlags({ base, keyFile: "~/.config/graphwatch-lite/token" }, at).error, base);
  }
});

test("another machine needs https, key file or not", () => {
  for (const base of ["http://gw.example.com", "http://10.0.0.5:7717", "http://127.0.0.1.example.com"]) {
    assert.match(m.endpointError({ name: "a", base, keyFile: "/k" }), /https/, base);
    assert.match(m.endpointError({ name: "a", base }), /https/, base);
  }
  for (const base of ["http://127.0.0.1:1", "http://localhost/api", "http://[::1]:2", "https://gw.example.com"]) {
    assert.equal(m.endpointError({ name: "a", base, keyFile: "/k" }), "", base);
  }
});

const inFolders = m.parseGraphs(JSON.stringify([
  { id: "1", slug: "r", name: "release", data: { folder: "Clients/Acme" } },
  { id: "2", slug: "a", name: "Audit", data: { folder: " Clients / Acme/ " } },
  { id: "3", slug: "b", name: "Billing", data: { folder: "Clients" } },
  { id: "4", slug: "z", name: "Zeta", data: {} },
  { id: "5", slug: "o", name: "ops", data: { folder: "archive" } },
  { id: "6", slug: "n", name: "Notes" },
]));
const tree = (counts = {}, closed = [], filter = "") =>
  m.directory(inFolders, counts, new Set(closed), filter).map((r) =>
    r.kind === "folder"
      ? `${"  ".repeat(r.depth)}${r.open ? "v" : ">"} ${r.name} (${r.count}) ${r.needs}${r.partial ? "+" : ""}`
      : `${"  ".repeat(r.depth)}${r.graph.name}${r.where ? ` [${r.where}]` : ""}`);
const waiting = (n) => ({ at: 1, items: Array(n).fill({}) });

test("a graph's folder is data.folder, cleaned; root when there is none", () => {
  assert.deepEqual(inFolders.map((g) => g.folder), ["Clients/Acme", "Clients/Acme", "Clients", "", "archive", ""]);
});

test("the directory: folders before graphs, by name whatever the case, open until closed", () => {
  const counts = { 1: waiting(2), 2: waiting(0), 3: waiting(1), 4: waiting(0), 5: waiting(0), 6: waiting(0) };
  assert.deepEqual(tree(counts), [
    "v archive (1) 0",
    "  ops",
    "v Clients (3) 3",
    "  v Acme (2) 2",
    "    Audit",
    "    release",
    "  Billing",
    "Notes",
    "Zeta",
  ]);
  assert.deepEqual(tree(counts, ["Clients"]), ["v archive (1) 0", "  ops", "> Clients (3) 3", "Notes", "Zeta"]);
});

test("a folder's total says when some graph under it has not been read", () => {
  assert.ok(tree({ 1: waiting(2) }).includes("v Clients (3) 2+"));
});

test("a filter lists the matching graphs with their folder, closed folders too", () => {
  assert.deepEqual(tree({}, ["Clients"], "  AU "), ["Audit [Clients/Acme]"]);
  assert.deepEqual(tree({}, [], "nothing"), []);
});

test("the question names a graph with its folder", () => {
  assert.equal(m.planName(inFolders[0], inFolders), "Clients/Acme/release");
  assert.equal(m.planName(inFolders[3], inFolders), "Zeta");
});

test("graphs never read are read in bigger batches than re-reads", () => {
  const graphs = Array.from({ length: 100 }, (_, i) => ({ id: `g${i}`, name: `g${i}` }));
  const counts = {};
  let passes = 0;
  while (m.totals(graphs, counts).read < 100) {
    for (const id of m.dueGraphs(graphs, counts, "g0", 4, 12)) counts[id] = { at: ++passes, items: [] };
    assert.ok(passes < 200);
  }
  assert.equal(m.dueGraphs(graphs, counts, "g0", 4, 12).length, 5);
});

test("the graph tab opens in a space on this computer, pinned to its endpoint", () => {
  const what = { endpoint: { id: "e1", base: "https://gw.example.com", keyFile: "" }, graph: "g", name: "A/B" };
  const here = m.graphPlan(what, [{ id: "s1", active: true }]);
  assert.equal(here.name, "tab.new");
  assert.equal(here.args.mod, "graphwatch");
  assert.deepEqual(here.args.props, { view: "graph", endpoint: "e1", base: "https://gw.example.com", keyFile: "", graph: "g", name: "A/B" });
  assert.equal(here.args.space, undefined);
  assert.equal(m.graphPlan(what, [{ id: "r", active: true, machine: "box" }, { id: "l" }]).args.space, "l");
  assert.equal(m.graphPlan(what, [{ id: "r", active: true, machine: "box" }]), null);
});

test("a copy in a hidden tab does not count another copy's tab as its own", () => {
  const spaces = [{ active: true, tabs: [{ id: "t1", active: true }, { id: "t2" }] }];
  const panes = [{ mod: "graphwatch", tab: "t1" }, { mod: "graphwatch", tab: "t2" }];
  assert.equal(m.ownTab({ panes, spaces }), "t1");
  assert.equal(m.ownTab({ panes, spaces, overlay: "o" }), null);
  assert.equal(m.shown({ panes, spaces, tab: "t2" }), false);
  assert.equal(m.shown({ panes, spaces, tab: "t1" }), true);
});

test("needs-you items with no drawn step are listed anyway", () => {
  const items = [{ type: "gate", id: "n1", node: "ship" }, { type: "review", id: "r", node: "" }];
  const tied = (s, n) => s.needs_you.filter((i) => i.id === n.id);
  assert.deepEqual(m.looseItems({ nodes: [{ id: "n1" }], needs_you: items }, tied), [items[1]]);
  assert.deepEqual(m.looseItems({ needs_you: items }, tied), items);
});

test("no credential is said as what to do, not as graphwatch's list cut off", () => {
  const r = { code: 1, stdout: "", stderr: "graphwatch: no credential found. Looked, in order, at:\n  1. --api-key-file\n  2. GRAPH_AUTH_HELPER\n" };
  assert.equal(m.said(r), "Not signed in. Run `graphwatch login` in a terminal.");
  assert.equal(m.said(r, "https://gw.example.com"), "Not signed in. Run `graphwatch login --base https://gw.example.com` in a terminal.");
});

test("a shared name is told apart by the end of its slug", () => {
  const all = [{ id: "1", name: "n", slug: "kitchen-loop-1790701747" }, { id: "2", name: "n", slug: "b" }, { id: "3", name: "m", slug: "c" }];
  assert.deepEqual(all.map((g) => m.graphTag(g, all)), ["…701747", "b", ""]);
});

test("an added endpoint with no key file is run without the environment's credentials", () => {
  const unset = ["-u", "GRAPH_API_KEY", "-u", "ENFORCER_API_KEY", "-u", "GRAPH_AUTH_HELPER"];
  assert.deepEqual(m.command("gw", ["graphs", "--base", "https://a.example"]), ["env", [...unset, "gw", "graphs", "--base", "https://a.example"]]);
  assert.deepEqual(m.command("gw", ["graphs"]), ["gw", ["graphs"]]); // Hosted follows the environment
  assert.deepEqual(m.command("gw", ["graphs", "--base", "b", "--api-key-file", "/k"])[0], "gw");
  assert.deepEqual(m.watchArgv("gw", "g1", ["--base", "https://a.example"]), ["env", ...unset, "gw", "--graph", "g1", "--base", "https://a.example"]);
  // Run for real, with dummy values: nothing of them reaches the program.
  const [cmd, args] = m.command("/bin/sh", ["-c", 'printf "[%s]" "$GRAPH_API_KEY$ENFORCER_API_KEY$GRAPH_AUTH_HELPER"', "--base"]);
  const env = { PATH: process.env.PATH, GRAPH_API_KEY: "dummy-a", ENFORCER_API_KEY: "dummy-b", GRAPH_AUTH_HELPER: "dummy-c" };
  assert.equal(execFileSync(cmd, args, { env }).toString(), "[]");
});

test("a name from the server cannot reorder or flood a question", () => {
  assert.equal(m.clean("safe\u202egnp.exe\u2066\u200b\u0007\n next"), "safegnp.exe next");
  assert.equal([...m.clean("x".repeat(500))].length, 80);
  const [graph] = m.parseGraphs(JSON.stringify([{ id: "g-1", name: "A\u202eB\u0000" }]));
  assert.equal(graph.name, "AB");
  assert.equal(m.askedName(graph, [graph]), "“AB” (g-1)");
});
