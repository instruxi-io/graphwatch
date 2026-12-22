// Draws the view with stand-ins for the app's modules, so the drawing code runs
// outside the app. node --test mods/graphwatch/
import test from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { small, forty } from "./graph-samples.js";

const scrolled = [];
globalThis.stubs = { scrolled };
const element = () => {
  const el = { children_: [], text: [], handlers: {}, id_: null };
  const proxy = new Proxy(el, {
    get(target, name) {
      if (name in target) return target[name];
      return (...args) => {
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
    export const ScrollHandle = { new: () => ({ scroll_to_item: (i) => globalThis.stubs.scrolled.push(i) }) };`,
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

const cx = { notify() {} };
const walk = (el, out = []) => (out.push(el), el.children_.forEach((c) => walk(c, out)), out);
const find = (view, id) => walk(view.render(cx)).find((e) => e.id_ === id);
const words = (view) => walk(view.render(cx)).flatMap((e) => e.text);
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
  assert.equal(walk(open(forty()).render(cx)).filter((e) => e.id_?.startsWith("step-")).length, 40);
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

test("the zoom buttons resize the steps and stop at the ends", () => {
  const view = open(small());
  find(view, "zoom-in").handlers.on_click({}, cx);
  assert.equal(view.zoom, 1);
  for (let i = 0; i < 9; i++) find(view, "zoom-out").handlers.on_click({}, cx);
  assert.equal(view.zoom, 0.5);
  assert.ok(words(view).includes("50%"));
});

test("a folded group says how many steps it holds", () => {
  const view = open(forty());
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
  view.update({ snapshot: { ...forty(), epoch: 3 } });
  assert.equal(scrolled.length, 2);
});
