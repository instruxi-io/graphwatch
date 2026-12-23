// Draws the view with stand-ins for the app's modules, so the drawing code runs
// outside the app. node --test mods/graphwatch/
import test from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { small, forty } from "./graph-samples.js";
import { SIZE, sized } from "./graph-layout.js";

const scrolled = [], timers = [], later = [];
const at = { x: 0, y: 0 };
globalThis.stubs = { scrolled, at };
const element = () => {
  const el = { children_: [], text: [], handlers: {}, calls: {}, id_: null };
  const proxy = new Proxy(el, {
    get(target, name) {
      if (name in target) return target[name];
      return (...args) => {
        target.calls[name] = args;
        if (name === "child" || name === "children") {
          for (const c of args.flat()) typeof c === "string" ? target.text.push(c) : target.children_.push(c);
        } else if (name === "id") target.id_ = args[0];
        else if (name.startsWith("on_")) target.handlers[name] = args.at(-1);
        return proxy;
      };
    },
  });
  return proxy;
};
globalThis.stubs.element = element;
globalThis.window = { paint_path: element };
const modules = {
  "gpui-kit": `export class View {}
    export const div = () => globalThis.stubs.element();
    const path = new Proxy({}, { get: (_t, n) => () => n === "build" ? {} : path });
    export const PathBuilder = { stroke: () => path };
    export const Background = { solid: () => ({}) };`,
  "gpui-base": `export const v_flex = () => globalThis.stubs.element();
    export const h_flex = v_flex;
    export const Scrollbar = { new: () => globalThis.stubs.element() };
    export const ScrollHandle = { new: () => ({
      scroll_to_item: (i) => globalThis.stubs.scrolled.push(i),
      offset: () => ({ ...globalThis.stubs.at }),
      viewport_size: () => ({ width: 0, height: 0 }),
    }) };`,
  herdr: `export const theme = () => ({ surface: "#181a1f" });
    export const settings = () => ({ zoom: 1 });`,
};
registerHooks({
  resolve: (specifier, context, next) => modules[specifier]
    ? { url: `stub:${specifier}`, shortCircuit: true } : next(specifier, context),
  load: (url, context, next) => url.startsWith("stub:")
    ? { format: "module", source: modules[url.slice(5)], shortCircuit: true } : next(url, context),
});
const { PlanGraph } = await import("./graph.js");
const { markOn } = await import("./motion.js");

let notified = 0;
const cx = { notify() { notified++; }, focus_handle: () => ({ focus() {}, is_focused: () => true }), timer: { every: (_ms, run) => timers.push(run), after: (ms, run) => later.push({ ms, run }) } };
const walk = (el, out = []) => (out.push(el), el.children_.forEach((c) => walk(c, out)), out);
const find = (view, id) => walk(view.render(cx)).find((e) => e.id_ === id);
const words = (view) => walk(view.render(cx)).flatMap((e) => e.text);
const open_at_full = (s) => {
  const view = open(s);
  size(view);
  return find(view, "step-plan").calls.left;
};
const open = (snapshot) => {
  const view = new PlanGraph();
  view.init({ snapshot }, cx);
  return view;
};

test("draws nothing but a note without a snapshot", () => {
  assert.ok(words(open(null)).includes("No plan to draw yet."));
});

test("header and every step are drawn", () => {
  const all = words(open(small()));
  for (const s of ["Sample plan", "epoch 1", "needs you: 2", "1 over cap", "decide", "held", "over cap"]) {
    assert.ok(all.includes(s), s);
  }
  for (const n of small().nodes) assert.ok(all.includes(n.key), n.key);
  assert.ok(!words(open({ ...small(), epoch: 0 })).includes("epoch 0"));
  const tall = open(forty());
  size(tall, 1280, 2000);
  assert.equal(steps(tall).length, 40);
});

test("a click opens the side area, a second closes it, a refresh keeps it", () => {
  const view = open(small());
  find(view, "step-signoff").handlers.on_click({}, cx);
  assert.ok(words(view).includes("answers: approve, reject"));
  view.update({ snapshot: small() });
  assert.equal(view.selected, "signoff");
  find(view, "needs-schema").handlers.on_click({}, cx);
  assert.equal(view.selected, "schema");
  find(view, "detail-close").handlers.on_click({}, cx);
  assert.equal(view.selected, null);
});

const size = (view, width = 1240, height = 780) =>
  find(view, "plan-graph").handlers.on_size_change({ width, height }, cx);
const steps = (view) => walk(view.render(cx)).filter((e) => e.id_?.startsWith("step-")).map((e) => e.id_.slice(5));
// The unseen child the view asks the scroll area to show: where it was told to go.
const marker = (view) => walk(view.render(cx)).find((e) => e.id_ === "graph-scroll").children_.at(-1);
const many = (count, id = "many") => {
  const nodes = [], edges = [];
  for (let i = 0; i < count; i++) {
    nodes.push({ id: "n" + i, key: "step-" + i, kind: "task", state: i < 8 ? "ready" : "waiting", layer: Math.floor(i / 8), order: i % 8, folded: null });
    if (i >= 8) edges.push({ from: "n" + (i - 8), to: "n" + i });
  }
  return { graph: { id, title: id }, epoch: 1, counts: {}, needs_you: [], nodes, edges };
};

test("a 1000-step plan draws a screenful, and follows the scrolling", () => {
  Object.assign(at, { x: 0, y: 0 });
  timers.length = 0;
  const view = open(many(1000));
  size(view);
  assert.ok(steps(view).length < 150, String(steps(view).length));
  assert.ok(steps(view).includes("n0") && !steps(view).includes("n800"));
  timers.at(-1)(cx);
  notified = 0;
  at.y = 100 * SIZE.rowH;
  timers.at(-1)(cx);
  assert.equal(notified, 1);
  assert.ok(steps(view).includes("n800"));
  Object.assign(at, { x: 0, y: 0 });
});

test("a plan too large to draw says so and points at the terminal", () => {
  const view = open(many(3001, "huge"));
  size(view);
  assert.deepEqual(steps(view), []);
  assert.ok(words(view).some((w) => w.includes("graphwatch --graph huge")));
});

test("a selected step that a refresh takes away is let go", () => {
  const view = open(small());
  size(view);
  find(view, "step-signoff").handlers.on_click({}, cx);
  const s = small();
  view.update({ snapshot: { ...s, nodes: s.nodes.filter((n) => n.id !== "signoff") } });
  assert.equal(view.selected, null);
  // Laid out over the whole width again, not beside a side area that is gone.
  assert.deepEqual(walk(view.render(cx)).find((e) => e.id_ === "step-plan").calls.left, open_at_full({ ...s, nodes: s.nodes.filter((n) => n.id !== "signoff") }));
});

test("zoom keeps the middle of the view where it was", () => {
  Object.assign(at, { x: 0, y: 0 });
  const view = open(many(400));
  size(view);
  timers.at(-1)(cx);
  at.y = 2000;
  find(view, "zoom-out").handlers.on_click({}, cx);
  const height = 780 - 80, rows = 50;
  const want = (2000 + height / 2) * ((rows * sized(0.9).rowH) / (rows * SIZE.rowH)) - height / 2;
  assert.ok(Math.abs(marker(view).calls.top[0] - want) < 2, `${marker(view).calls.top[0]} ${want}`);
  Object.assign(at, { x: 0, y: 0 });
});

// The app copies everything reachable from a nested view's properties before an
// update, and refuses the update past 10,000 objects.
const reachable = (value, seen = new Set()) => {
  if (!value || (typeof value !== "object" && typeof value !== "function") || seen.has(value)) return seen;
  seen.add(value);
  for (const d of Object.values(Object.getOwnPropertyDescriptors(value))) reachable(d.value, seen);
  return seen;
};

test("a large plan is not held where the app would count it", () => {
  const view = open(many(1000));
  size(view);
  assert.ok(reachable(view).size < 100, String(reachable(view).size));
});

test("the zoom buttons resize the steps and stop at the ends", () => {
  const view = open(small());
  find(view, "zoom-in").handlers.on_click({}, cx);
  assert.equal(view.scale, 1);
  for (let i = 0; i < 9; i++) find(view, "zoom-out").handlers.on_click({}, cx);
  assert.equal(view.zoom, 0.5);
  assert.ok(words(view).includes("50%"));
});

test("a folded group says how many steps it holds", () => {
  const view = open(forty());
  size(view, 1280, 2000);
  find(view, "step-group:old-1").handlers.on_click({}, cx);
  assert.ok(words(view).includes("12 finished steps, drawn as one."));
});

test("it scrolls to the work once it has a width, and again only for another epoch", () => {
  scrolled.length = 0;
  const view = open(forty());
  assert.equal(scrolled.length, 0);
  find(view, "plan-graph").handlers.on_size_change({ width: 900, height: 600 }, cx);
  assert.equal(scrolled.length, 1);
  view.update({ snapshot: forty() });
  assert.equal(scrolled.length, 1);
  assert.ok(marker(view).calls.top[0] >= 0);
  view.update({ snapshot: { ...forty(), epoch: 3 } });
  assert.equal(scrolled.length, 2);
});

test("the parent is told the selected step, and that it went", () => {
  const told = [];
  const view = new PlanGraph();
  view.init({ snapshot: small(), onSelect: (id) => told.push(id) }, cx);
  size(view);
  find(view, "step-signoff").handlers.on_click({}, cx);
  assert.ok(words(view).includes("Answered below the drawing."));
  view.update({ snapshot: { ...small(), nodes: small().nodes.filter((n) => n.id !== "signoff") }, onSelect: (id) => told.push(id) });
  assert.deepEqual(told, ["signoff", null]);
});

const pick = (view, id) => find(view, `view-${id}`).handlers.on_click({}, cx);
const history = () => ({
  now: "2026-01-01T12:00:00Z",
  nodes: [{ node_id: "schema", key: "schema", segments: [{ kind: "work", actor: "agent", run_status: "succeeded", from: "2026-01-01T10:00:00Z", to: "2026-01-01T10:05:00Z" }] }],
});

test("every view draws and selects a step, and the pick is passed on", () => {
  const picked = [];
  const view = open(small());
  view.update({ snapshot: small(), onView: (id) => picked.push(id) });
  size(view);
  for (const id of ["branch", "mycelium"]) {
    pick(view, id);
    assert.equal(steps(view).length, small().nodes.length, id);
    find(view, "step-signoff").handlers.on_click({}, cx);
    assert.ok(words(view).includes("answers: approve, reject"), id);
    find(view, "detail-close").handlers.on_click({}, cx);
  }
  pick(view, "waterfall");
  assert.ok(words(view).some((w) => w.includes("Reading the plan's timeline")));
  view.update({ snapshot: small(), onView: (id) => picked.push(id), timeline: history() });
  find(view, "bar-schema").handlers.on_click({}, cx);
  assert.equal(view.selected, "schema");
  view.update({ snapshot: small(), onView: (id) => picked.push(id) });
  assert.ok(find(view, "bar-schema"), "a refresh without the timeline keeps it");
  pick(view, "activity");
  assert.ok(walk(view.render(cx)).some((e) => e.id_?.startsWith("log-schema|")));
  assert.deepEqual(picked, ["branch", "mycelium", "waterfall", "activity"]);
});

test("motion arrives on a new view, and none of it when the desktop asks for less", () => {
  later.length = 0;
  const view = open(small());
  size(view);
  // The drawing as a whole is never hidden while it arrives.
  const stage = () => walk(view.render(cx)).find((e) => e.id_ === "stage");
  assert.equal(stage().calls.opacity, undefined);
  later.at(-1).run(cx);
  // A step that changes state is ringed, then the ring is taken away.
  const s = small();
  s.nodes[1] = { ...s.nodes[1], state: "failed" };
  view.update({ snapshot: s });
  assert.ok(walk(view.render(cx)).some((e) => e.id_ === "flash-1-schema"));
  for (const t of later.splice(0)) t.run(cx);
  assert.ok(!walk(view.render(cx)).some((e) => e.id_?.startsWith("flash-")));
  // The running step glows, and only its mark repeats: a loop redraws the window every frame.
  const running = () => walk(view.render(cx));
  for (const id of ["layers", "branch", "mycelium"]) {
    pick(view, id);
    assert.ok(running().some((e) => e.id_?.startsWith("halo-")), id);
    assert.ok(!running().some((e) => e.calls.loop), id);
    assert.ok(running().some((e) => e.calls.frames), id);
    for (const e of running().filter((x) => x.calls.frames)) assert.deepEqual(e.calls.frames, [["◐", "◓", "◑", "◒"], 280], id);
  }
  view.update({ snapshot: s, still: true });
  later.length = 0;
  view.update({ snapshot: { ...s, epoch: 2 }, still: true });
  assert.equal(stage().calls.opacity, undefined);
  assert.equal(later.length, 0);
  // Nor does the running mark turn then, or with nothing running.
  assert.ok(!running().some((e) => e.calls.frames));
  assert.ok(running().some((e) => e.text.includes("◐")));
  view.update({ snapshot: { ...s, epoch: 3, counts: {}, nodes: s.nodes.map((n) => ({ ...n, state: "done" })) }, still: false });
  assert.ok(!running().some((e) => e.calls.frames));
});

test("nothing starts out hidden, and Waterfall moves nothing but the running mark", () => {
  const view = open(small());
  size(view);
  view.update({ snapshot: small(), view: "waterfall", timeline: history() });
  const drawn = walk(view.render(cx));
  assert.ok(!drawn.some((e) => e.calls.transition || e.calls.loop));
  for (const id of ["mycelium", "activity"]) {
    pick(view, id);
    assert.ok(!walk(view.render(cx)).some((e) => e.calls.opacity?.[0] === 0), id);
  }
  later.length = 0;
});

test("arrows walk the lines of a log, both lines of one step", () => {
  const view = open(small());
  size(view);
  view.update({ snapshot: small(), view: "activity", timeline: history() });
  const press = (key) => find(view, "plan-graph").handlers.on_key_down({ key, modifiers: {} }, { ...cx, stop_propagation() {} });
  press("down");
  assert.equal(view.selected, "schema");
  press("down");
  assert.equal(view.cursor, 1);
});

test("branch and mycelium do not move the picture about on a selection", () => {
  Object.assign(at, { x: 0, y: 0 });
  const view = open(many(200));
  size(view);
  for (const id of ["branch", "mycelium"]) {
    pick(view, id);
    assert.deepEqual(marker(view).calls.top, [0], id);
    assert.deepEqual(marker(view).calls.left, [0], id);
    view.select("n3", cx);
    assert.deepEqual(marker(view).calls.top, [0], id);
    view.select(null, cx);
  }
});

test("the mark turns slower on a large plan, where each redraw costs more", () => {
  const paced = (steps) => {
    let ms = 0;
    markOn({ frames: (_f, every) => { ms = every; } }, "◐", false, steps);
    return ms;
  };
  assert.equal(paced(12), 280);
  assert.equal(paced(200), 600);
});
