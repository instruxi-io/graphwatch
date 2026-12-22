// Graph Watch: the endpoints, the graphs, what waits on you, and Start Lite.
// All plan data comes from the `graphwatch` command line (--json), which holds
// the sign-in and the needs-you rules; this file only draws and presses.

import { View, div } from "gpui-kit";
import { v_flex, h_flex, InputState, Input } from "gpui-base";
import {
  exec, hc, readTextFile, shared, setShared, theme, checking, props, closeOverlay, run, spaces, panes, window,
} from "herdr";
import { Panel } from "./panel.js";
import { POLL_MS, itemView, stepCounts, directory, graphLabel, planName, totals, shown } from "./model.js";
import { sample } from "./sample.js";

const SAVED = "graphwatch.endpoints";
const LAST = "graphwatch.endpoint";
const CLOSED = "graphwatch.closed";
const RETRY_MS = 250;

export default class GraphWatch extends View {
  init(_props, cx) {
    this.inputs = {};
    this.adding = false;
    this.addError = "";
    this.openError = "";
    this.redraw = false;
    this.filter = "";
    const host = {
      exec: (cmd, args, opts) => exec(cmd, args, opts),
      hc: (args) => hc(args),
      readTextFile: (path) => readTextFile(path),
      health: async (port) => {
        try {
          const res = await fetch(`http://127.0.0.1:${port}/gwlite.v1.SystemService/Health`, {
            method: "POST",
            headers: { "Content-Type": "application/json", "Connect-Protocol-Version": "1" },
            body: "{}",
          });
          const body = await res.json();
          return res.status === 200 && ["ok", "degraded"].includes(body?.status) ? body : null;
        } catch {
          return null;
        }
      },
      sleep: (ms) => new Promise((done) => this.timers.push({ at: Date.now() + ms, done })),
      now: () => Date.now(),
      saved: () => shared(SAVED) ?? [],
      save: (list) => setShared(SAVED, list),
      closed: () => shared(CLOSED) ?? {},
      saveClosed: (map) => setShared(CLOSED, map),
    };
    this.timers = [];
    this.panel = new Panel(host, () => { this.redraw = true; }, shared(LAST) ?? "lite");
    if (checking()) {
      sample(this.panel);
      this.makeInputs();
      return;
    }
    // One clock: it wakes sleepers, redraws what changed, and reads again every
    // few seconds while somebody can see the panel. A task has to own the
    // context it notifies with, so the panel only raises a flag.
    this.last = 0;
    cx.timer.every(RETRY_MS, (cx) => this.pulse(cx));
    this.pulse(cx);
  }

  pulse(cx) {
    const now = Date.now();
    this.timers = this.timers.filter((t) => (t.at > now ? true : (t.done(), false)));
    const visible = shown({ window: window(), overlay: props()?.overlay, panes: panes(), spaces: spaces() });
    if (visible && now - this.last >= POLL_MS) {
      this.last = now;
      cx.spawn(async (cx) => {
        await this.panel.tick();
        this.flush(cx);
      });
    }
    // A field's typing does not redraw the list by itself.
    if (this.value("filter") !== this.filter) {
      this.filter = this.value("filter");
      this.redraw = true;
    }
    this.flush(cx);
  }

  flush(cx) {
    if (!this.redraw) return;
    this.redraw = false;
    this.makeInputs();
    cx.notify();
  }

  /** A field's state, made outside render. */
  input(key, placeholder) {
    if (!this.inputs[key]) this.inputs[key] = InputState.new({ value: "", placeholder });
    return this.inputs[key];
  }

  value(key) {
    return this.inputs[key]?.value() ?? "";
  }

  makeInputs() {
    for (const [key, label] of [["add.name", "name"], ["add.base", "https://gateway.example.com"], ["add.key", "key file (optional)"], ["filter", "Filter graphs"]]) {
      this.input(key, label);
    }
    for (const item of this.panel.counts[this.panel.selected]?.items ?? []) {
      for (const f of itemView(item).fields) this.input(`${item.id}.${f.name}`, f.label);
    }
  }

  act(cx, work) {
    cx.spawn(async (cx) => {
      const done = work();
      this.flush(cx);
      await done;
      this.flush(cx);
    });
  }

  async open() {
    const plan = await this.panel.watch(spaces());
    if (!plan) return;
    if (plan.error) {
      this.openError = plan.error;
      this.redraw = true;
      return;
    }
    try {
      // Over the window the tab would open behind this dialog.
      if (props()?.overlay) closeOverlay(props().overlay);
      run(plan.name, plan.args);
      this.openError = "";
    } catch (e) {
      this.openError = String(e?.message ?? e);
      this.redraw = true;
    }
  }

  button(id, label, t, onClick, primary = false) {
    const bg = primary ? t.solid : t.raised;
    return h_flex().id(id).h(26).px(10).flex_none().items_center().rounded(6).border(1).border_color(primary ? t.solid : t.input)
      .bg(bg).text_color(primary ? t.solid_foreground : t.foreground).cursor_pointer().hover((s) => s.opacity(0.85))
      .on_click((_e, cx) => this.act(cx, onClick)).child(label);
  }

  field(key, t) {
    const state = this.inputs[key];
    if (!state) return div();
    return Input.new(state).h(28).w_full().px(8).items_center().rounded(6).border(1).border_color(t.input).bg(t.background).text_color(t.foreground);
  }

  note(text, color) {
    return div().w_full().flex_none().text_color(color).child(text);
  }

  renderEndpoints(t) {
    const p = this.panel;
    const chips = p.endpoints().map((e) => {
      const on = e.id === p.endpoint().id;
      return this.button(`ep-${e.id}`, e.name, t, () => {
        setShared(LAST, e.id);
        return p.setEndpoint(e.id);
      }, on);
    });
    chips.push(this.button("ep-add", this.adding ? "Cancel" : "Add…", t, () => {
      this.adding = !this.adding;
      this.addError = "";
      this.redraw = true;
    }));
    const out = [h_flex().w_full().flex_none().flex_wrap().gap(6).children(chips)];
    const e = p.endpoint();
    if (!["lite", "hosted"].includes(e.id)) {
      out.push(h_flex().w_full().gap(8).items_center()
        .child(div().flex_1().min_w(0).truncate().text_color(t.dim).child(`${e.base}${e.keyFile ? ` · key file ${e.keyFile}` : ""}`))
        .child(this.button("ep-remove", "Remove", t, () => p.removeEndpoint(e.id))));
    }
    if (e.id === "hosted") out.push(this.note("graphwatch's own server and sign-in (run `graphwatch login` once).", t.dim));
    if (this.adding) {
      out.push(v_flex().w_full().flex_none().gap(4)
        .child(this.field("add.name", t))
        .child(this.field("add.base", t))
        .child(this.field("add.key", t))
        .child(h_flex().gap(8).items_center()
          .child(this.button("ep-save", "Save endpoint", t, () => {
            this.addError = p.addEndpoint({ name: this.value("add.name"), base: this.value("add.base"), keyFile: this.value("add.key") });
            if (!this.addError) {
              this.adding = false;
              setShared(LAST, p.endpointId);
              for (const k of ["add.name", "add.base", "add.key"]) this.inputs[k].set_value("");
            }
            this.redraw = true;
          }, true))
          .child(div().flex_1().text_color(t.blocked).child(this.addError))));
    }
    return out;
  }

  renderLite(t) {
    const p = this.panel;
    if (p.endpoint().kind !== "lite") return [];
    if (!p.lite) return [this.note("Looking for Graph Watch Lite…", t.dim)];
    if (p.lite.running) return [this.note(`Lite is running on port ${p.lite.port}.`, t.dim)];
    const out = [this.note(p.lite.reason, t.muted)];
    if (p.tools?.gwlite) {
      out.push(h_flex().child(this.button("start", p.starting ? "Starting…" : "Start Lite", t, () => p.startLite(), true)));
    } else {
      out.push(this.note("gwlite was not found on PATH, in ~/.local/bin, ~/go/bin or the Graph Watch Lite app. Install Graph Watch Lite to start it here.", t.blocked));
    }
    if (p.startError) out.push(this.note(p.startError, t.blocked));
    return out;
  }

  /** The graphs as the Lite app's explorer shows them: folders that open and close, graphs inside. */
  renderGraphs(t) {
    const p = this.panel;
    if (p.loaded && p.graphs.length === 0) return [this.note("No graphs on this endpoint.", t.dim)];
    if (!p.graphs.length) return [];
    const needing = (n) => (n > 0 ? `${n} need${n === 1 ? "s" : ""} you` : "");
    const row = (id, depth) => h_flex().id(id).w_full().flex_none().h(26).pr(8).pl(8 + 12 * depth).gap(6).items_center()
      .rounded(6).cursor_pointer().hover((s) => s.bg(t.hover));
    const name = (text) => div().flex_1().min_w(0).truncate().child(text);
    const rows = directory(p.graphs, p.counts, p.closedFolders(), this.filter).map((r) => {
      if (r.kind === "folder") {
        return row(`f-${r.path}`, r.depth)
          .on_click((_e, cx) => this.act(cx, () => p.toggle(r.path)))
          .child(div().w(10).flex_none().text_color(t.muted).child(r.open ? "▾" : "▸"))
          .child(name(r.name).font_semibold())
          .child(div().flex_none().text_color(t.blocked).child(`${needing(r.needs)}${r.partial ? " …" : ""}`))
          .child(div().flex_none().text_color(t.dim).child(String(r.count)));
      }
      const g = r.graph;
      const c = p.counts[g.id];
      const n = c?.items?.length;
      const mark = c?.error ? "?" : n === undefined ? "…" : needing(n);
      return row(`g-${g.id}`, r.depth)
        .when(g.id === p.selected, (el) => el.bg(t.selected))
        .on_click((_e, cx) => this.act(cx, () => p.select(g.id)))
        .child(div().w(10).flex_none())
        .child(name(graphLabel(g, p.graphs)))
        .when(Boolean(r.where), (el) => el.child(div().flex_none().text_color(t.dim).child(r.where)))
        .child(div().flex_none().text_color(n > 0 ? t.blocked : t.dim).child(mark));
    });
    return [
      this.field("filter", t),
      rows.length
        ? v_flex().id("graphs").w_full().flex_none().max_h(240).overflow_y_scroll().children(rows)
        : this.note(`No graph matches "${this.filter.trim()}".`, t.dim),
    ];
  }

  renderItem(item, t) {
    const p = this.panel;
    const view = itemView(item);
    const asking = p.confirm?.item === item.id;
    const card = v_flex().w_full().flex_none().gap(6).p(10).rounded(8).border(1).border_color(asking ? t.accent : t.border).bg(t.raised)
      .child(h_flex().w_full().gap(8).items_center()
        .child(div().flex_none().text_color(t.ansi3).child(item.type === "gate" ? "◇" : item.type === "held" ? "◫" : "◈"))
        .child(div().flex_1().min_w(0).truncate().font_semibold().child(item.node || "the graph"))
        .child(div().flex_none().text_color(t.dim).child(view.kind)))
      .child(div().w_full().child(view.title));
    if (view.detail) card.child(div().w_full().text_color(t.muted).child(view.detail));
    if (view.none) card.child(div().w_full().text_color(t.dim).child(view.none));
    else if (asking) {
      // At the far side from the button just pressed, so a second click lands on nothing.
      card.child(div().w_full().font_semibold().child(p.confirm.sentence))
        .child(h_flex().w_full().justify_end().gap(8)
          .child(this.button(`no-${item.id}`, "Cancel", t, () => p.cancel()))
          .child(this.button(`yes-${item.id}`, p.answering ? "Sending…" : "Confirm", t, () => p.answer(), true)));
    } else {
      for (const f of view.fields) card.child(this.field(`${item.id}.${f.name}`, t));
      card.child(h_flex().w_full().flex_wrap().gap(6).children(view.buttons.map((word, i) =>
        this.button(`a-${item.id}-${i}`, word, t, () => {
          const values = Object.fromEntries(view.fields.map((f) => [f.name, this.value(`${item.id}.${f.name}`)]));
          p.ask(item, word, values);
        }))));
    }
    if (p.errors[item.id]) card.child(div().w_full().text_color(t.blocked).child(p.errors[item.id]));
    return card;
  }

  renderSelected(t) {
    const p = this.panel;
    const graph = p.graphs.find((g) => g.id === p.selected);
    if (!graph) return [];
    const c = p.counts[graph.id];
    const out = [
      h_flex().w_full().flex_none().gap(8).items_center().pt(6).border_t(1).border_color(t.border)
        .child(div().flex_1().min_w(0).truncate().text_size(14).font_semibold().child(planName(graph, p.graphs)))
        .child(this.button("open", "Open", t, () => this.open())),
      h_flex().w_full().flex_none().flex_wrap().gap(10).children(
        stepCounts(p.nodes[graph.id], c?.items).map((s) => h_flex().gap(4)
          .child(div().text_color(t[s.color]).child(s.mark))
          .child(div().text_color(t.muted).child(`${s.n} ${s.label}`)))),
    ];
    if (this.openError) out.push(this.note(this.openError, t.blocked));
    if (p.message) out.push(this.note(p.message, t.ansi6));
    if (c?.error) out.push(this.note(c.error, t.blocked));
    if (c?.items) {
      out.push(this.note(c.items.length ? `Needs you (${c.items.length})` : "Nothing needs you.", t.foreground));
      out.push(...c.items.map((item) => this.renderItem(item, t)));
    }
    return out;
  }

  render() {
    const t = theme();
    const p = this.panel;
    const all = totals(p.graphs, p.counts);
    const badge = !p.loaded ? "" : `${all.needs} need${all.needs === 1 ? "s" : ""} you${all.read < all.of ? ` · read ${all.read} of ${all.of} graphs` : ""}`;
    const body = v_flex().id("graphwatch").size_full().overflow_y_scroll().p(12).gap(8).bg(t.surface).text_color(t.foreground).text_size(12)
      .child(h_flex().w_full().flex_none().items_center().gap(8)
        .child(div().flex_1().text_size(15).font_semibold().child("Graph Watch"))
        .child(div().flex_none().text_color(all.needs > 0 ? t.blocked : t.dim).child(badge))
        .when(Boolean(props()?.overlay), (el) => el.child(this.button("close", "Close (Esc)", t, () => closeOverlay(props().overlay)))))
      .children(this.renderEndpoints(t))
      .children(this.renderLite(t));
    if (p.tools && !p.tools.graphwatch) {
      body.child(this.note("graphwatch was not found on PATH, in ~/.local/bin, ~/go/bin, /usr/local/bin or /opt/homebrew/bin.", t.blocked));
      body.child(this.note("Install it with `go install github.com/instruxi-io/graphwatch@latest`, or take a binary from github.com/instruxi-io/graphwatch/releases. This panel finds it on its next look.", t.muted));
    }
    if (p.graphsError) body.child(this.note(p.graphsError, t.blocked));
    return body.children(this.renderGraphs(t)).children(this.renderSelected(t));
  }
}
