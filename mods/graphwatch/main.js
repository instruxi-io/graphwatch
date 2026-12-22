// Graph Watch: the endpoints, the graphs, what waits on you, and Start Lite.
// Opened with props `{view: "graph", …}` it is instead the graph tab: one plan
// drawn natively, with the same cards and the same confirm to answer it.
// All plan data comes from the `graphwatch` command line (--json), which holds
// the sign-in and the needs-you rules; this file only draws and presses.

import { View, div } from "gpui-kit";
import { v_flex, h_flex, InputState, Input, TextareaState, Textarea, ScrollHandle } from "gpui-base";
import {
  exec, hc, readTextFile, pickFiles, shared, setShared, theme, checking, props, closeOverlay, run, spaces, panes, window,
} from "herdr";
import { Panel } from "./panel.js";
import { COSTS, working, stateLine } from "./draft.js";
import { POLL_MS, itemView, stepCounts, directory, listKey, rowKey, graphLabel, planName, totals, shown, ownTab, looseItems, tabKey, isGraphTab, mayRead } from "./model.js";
import { PlanGraph } from "./graph.js";
import { viewId, wantsTimeline } from "./graph-views.js";
import { itemsFor } from "./graph-layout.js";
import { sample, sampleGraph } from "./sample.js";

const SAVED = "graphwatch.endpoints";
const LAST = "graphwatch.endpoint";
const CLOSED = "graphwatch.closed";
const TABS = "graphwatch.tabs"; // the graph tab of each endpoint and graph
const FOCUS = "graphwatch.focus"; // the step a graph tab is asked to show
const FOCUS_MS = 120000; // a tab opened this soon after the press still goes to it
const SPACE_MS = 10000;
const FOLDER = "graphwatch.folder"; // where workers work
const VIEW = "graphwatch.view"; // how a graph tab draws
const DRAFT = "graphwatch.draft"; // the plan being drafted from a description
const RETRY_MS = 250;

export default class GraphWatch extends View {
  init(_props, cx) {
    this.inputs = {};
    this.adding = false;
    this.addError = "";
    this.openError = "";
    this.opening = false;
    this.redraw = false;
    this.filter = "";
    this.newPlan = false;
    this.planFrom = "describe"; // or "file"
    this.areas = {};
    this.workers = 1;
    this.focus = null; // asked for and not yet shown
    this.focused = 0;
    this.keys = cx.focus_handle();
    this.list = ScrollHandle.new();
    this.cursor = ""; // the row the keys are on
    this.tookKeys = false;
    this.pulses = 0;
    this.inFilter = false;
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
      openTabs: () => shared(TABS) ?? {},
      savedDraft: () => shared(DRAFT) ?? null,
      saveDraft: (d) => setShared(DRAFT, d),
      pickFiles: (options) => pickFiles(options),
    };
    this.timers = [];
    const given = props();
    this.pinned = given?.view === "graph" ? given : null;
    this.step = null;
    this.drawnText = null;
    this.tab = undefined;
    this.panel = new Panel(host, () => { this.redraw = true; },
      this.pinned ? this.pinned.endpoint : shared(LAST) ?? "lite", this.pinned);
    // Told by the drawing which step is selected. It has no context of ours, so
    // the clock redraws.
    this.onStep = (id) => {
      if (id === this.step) return;
      this.step = id;
      this.panel.message = "";
      // A question asked about another step is not left waiting out of sight.
      if (this.panel.confirm) this.panel.cancel();
      this.redraw = true;
    };
    this.mode = viewId(checking() ? "layers" : shared(VIEW));
    this.panel.wantsTimeline = !!this.pinned && wantsTimeline(this.mode);
    // Told by the drawing which view was picked; the clock reads and redraws.
    this.onView = (id) => {
      this.mode = id;
      setShared(VIEW, id);
      this.panel.wantsTimeline = wantsTimeline(id);
      if (this.panel.wantsTimeline) {
        this.panel.nextAt = 0;
        this.last = 0;
      }
      this.redraw = true;
    };
    // Told by the drawing what to read: an epoch, or finished steps unfolded.
    this.onDraw = (change) => {
      this.panel.redrawAs(change);
      this.redraw = true;
    };
    if (this.pinned) this.graph = cx.new(PlanGraph, { snapshot: null, onSelect: this.onStep, onView: this.onView, onDraw: this.onDraw, view: this.mode });
    if (checking()) {
      if (this.pinned) this.graph.set_props({ snapshot: sampleGraph(this.panel), onSelect: this.onStep });
      else sample(this.panel);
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
    const where = { window: window(), overlay: props()?.overlay, panes: panes(), spaces: spaces() };
    // Looked for again if this copy's pane was moved to another tab.
    // A graph tab knows its own by name: after a reload the tab on screen may be
    // another plan's, and this copy would then stop reading while on show.
    const named = this.pinned && where.spaces.flatMap((s) => s.tabs ?? [])
      .find((t) => isGraphTab(t.id, this.pinned.name, where.spaces, where.panes))?.id;
    if (named) this.tab = named;
    else if (!this.tab || !where.panes.some((p) => p.mod === "graphwatch" && p.tab === this.tab)) this.tab = ownTab(where);
    const visible = shown({ ...where, tab: this.tab });
    this.claimTab(where);
    // The dialog takes the keyboard when it opens, once it has been drawn.
    if (!this.tookKeys && this.pulses++ && !this.pinned && where.overlay) {
      this.tookKeys = true;
      this.keys.focus();
    }
    this.takeFocus();
    if (this.awaiting && !this.opening) this.openAwaited(where.spaces, now);
    if (mayRead(visible, this.hasRead) && now - this.last >= POLL_MS && this.panel.due()) {
      this.last = now;
      this.hasRead = true;
      cx.spawn(async (cx) => {
        await this.panel.poll();
        this.flush(cx);
      });
    }
    if (visible && this.newPlan && this.panel.draft) {
      cx.spawn(async (cx) => {
        await this.panel.planPoll();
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

  /** An Open that had no space on this computer to go in. */
  openAwaited(spaces, now) {
    const { make, until } = this.awaiting;
    if (spaces.some((s) => !s.machine)) {
      this.awaiting = null;
      this.launch(make);
    } else if (now > until) {
      this.awaiting = null;
      this.openError = "No space on this computer could be made: make one, then Open again.";
      this.redraw = true;
    }
  }

  /** A graph tab says which tab it is in, so that Open can go back to it. */
  claimTab({ panes, spaces }) {
    if (!this.pinned || !this.tab || !isGraphTab(this.tab, this.pinned.name, spaces, panes)) return;
    const key = tabKey(this.pinned);
    const tabs = shared(TABS) ?? {};
    if (tabs[key] !== this.tab) setShared(TABS, { ...tabs, [key]: this.tab });
  }

  /** A "Show in plan" pressed in the panel, for this tab's plan. */
  takeFocus() {
    if (!this.pinned) return;
    const asked = shared(FOCUS);
    if (!asked || asked.at === this.focused || asked.key !== tabKey(this.pinned) || Date.now() - asked.at > FOCUS_MS) return;
    this.focused = asked.at;
    this.focus = asked;
    this.redraw = true;
  }

  /** The drawn step the asked-for item is about. */
  focusStep(data) {
    const { item } = this.focus;
    const node = data.nodes.find((n) => itemsFor(data, n).some((i) => i.id === item.id))
      ?? data.nodes.find((n) => n.key === item.node || n.id === item.id);
    this.panel.message = node ? "" : `${item.node || "That step"} is not drawn in this plan any more.`;
    return node ? { id: node.id, at: this.focus.at } : null;
  }

  flush(cx) {
    if (!this.redraw) return;
    this.redraw = false;
    this.makeInputs();
    const read = this.pinned && this.panel.snapshot();
    const history = this.pinned ? this.panel.timeline() : null;
    const drawn = read && `${read.text}\u0000${history?.text ?? ""}\u0000${history?.error ?? ""}\u0000${JSON.stringify(this.panel.drawing)}`;
    if (read && (drawn !== this.drawnText || this.focus)) {
      this.drawnText = drawn;
      const focus = this.focus ? this.focusStep(read.data) : null;
      this.focus = null;
      this.graph.set_props({
        snapshot: read.data, onSelect: this.onStep, onView: this.onView, onDraw: this.onDraw, view: this.mode, focus,
        folds: this.panel.drawing,
        timeline: history?.data ?? null, timelineError: history?.error ?? "",
      });
    }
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
    for (const [key, label] of [["add.name", "name"], ["add.base", "https://gateway.example.com"], ["add.key", "key file (optional)"], ["filter", "Filter graphs"], ["plan", "/path/to/plan.json"], ["draft.folder", "folder to save in (optional), e.g. Work/Releases"], ["folder", "folder to work in (default ~/apps)"]]) {
      this.input(key, label);
    }
    for (const [key, placeholder] of [["prompt", "What should the plan get done?"], ["changes", "Ask for changes, or answer the planner"]]) {
      if (!this.areas[key]) this.areas[key] = TextareaState.new({ value: "", placeholder, rows: key === "prompt" ? 5 : 2 });
    }
    if (!this.watched && this.inputs.filter) {
      this.watched = true;
      this.inputs.filter.on("focus", () => { this.inFilter = true; });
      this.inputs.filter.on("blur", () => { this.inFilter = false; });
    }
    if (!this.folderSet && this.inputs.folder) {
      this.folderSet = true;
      const saved = checking() ? "" : shared(FOLDER);
      if (saved) this.inputs.folder.set_value(saved);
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

  rows() {
    const p = this.panel;
    return directory(p.graphs, p.counts, p.closedFolders(), this.value("filter"));
  }

  /** The row the keys are on: the one last moved to or clicked, else the chosen graph's. */
  cursorIn(rows) {
    return rows.some((r) => rowKey(r) === this.cursor) ? this.cursor : `g:${this.panel.selected}`;
  }

  /** Arrows, Enter and "/" in the panel. No key starts a run or answers anything. */
  onKey(e, cx) {
    const m = e.modifiers;
    if (m?.control || m?.alt || m?.platform || m?.shift) return;
    const p = this.panel;
    // The list is not on screen while a new plan is being made.
    if (this.planning()) return;
    let key = e.key;
    if (!this.keys.is_focused()) {
      // A field has the keyboard: only leaving the filter for the list is ours.
      if (!this.inFilter || (key !== "down" && key !== "enter")) return;
      this.inputs.filter.blur();
      this.keys.focus();
      this.cursor = "";
      const first = this.rows()[0];
      if (!first) return;
      cx.stop_propagation();
      this.cursor = rowKey(first);
      this.list.scroll_to_item(0);
      this.redraw = true;
      if (first.kind === "graph") this.act(cx, () => p.select(first.graph.id));
      else this.flush(cx);
      return;
    }
    if (key === "/") {
      if (!p.graphs.length || !this.inputs.filter) return;
      cx.stop_propagation();
      this.inputs.filter.focus();
      return;
    }
    if (!["up", "down", "left", "right", "enter"].includes(key)) return;
    const rows = this.rows();
    if (!rows.length) return;
    cx.stop_propagation();
    const at = this.cursorIn(rows);
    const move = listKey(rows, at, key);
    this.cursor = move.cursor;
    if (move.index !== undefined) this.list.scroll_to_item(move.index);
    this.redraw = true;
    if (move.act === "toggle") this.act(cx, () => p.toggle(move.path));
    else if (move.act === "select" && move.id !== p.selected) {
      this.openError = "";
      this.act(cx, () => p.select(move.id));
    } else if (move.act === "open") {
      this.act(cx, () => {
        if (move.id !== p.selected) p.select(move.id);
        return this.open();
      });
    } else this.flush(cx);
  }

  /** Open: the plan drawn natively in a tab. Terminal view: graphwatch's own. */
  open() {
    return this.launch(() => this.panel.draw(spaces(), panes()));
  }

  terminal() {
    return this.launch(() => this.panel.watch(spaces()));
  }

  /** Open, and go to the step this item is about. */
  show(item) {
    const e = this.panel.endpoint();
    setShared(FOCUS, {
      key: tabKey({ endpoint: e.id, base: e.base, keyFile: e.keyFile, graph: this.panel.selected }),
      item: { id: item.id, node: item.node ?? "" },
      at: Date.now(),
    });
    return this.open();
  }

  async choose() {
    try {
      const files = await pickFiles({ prompt: "A plan document (JSON)", multiple: false });
      if (files?.[0]) this.inputs.plan.set_value(files[0]);
    } catch (e) {
      this.panel.importError = `No file picker here (${String(e?.message ?? e)}): type the path.`;
    }
    this.redraw = true;
  }

  /** Whether the new plan view stands where the list and the chosen plan do. */
  planning() {
    const p = this.panel;
    return this.newPlan && p.endpoint().id === "lite" && Boolean(p.lite?.running && p.tools?.gwlite);
  }

  renderNewPlan(t) {
    const p = this.panel;
    if (p.endpoint().id !== "lite") return [this.note("New plan files into Lite on this computer only.", t.dim)];
    if (!p.lite?.running || !p.tools?.gwlite) return [];
    const open = this.button("new", this.newPlan ? "← Back to plans" : p.draft ? "New plan… (draft waiting)" : "New plan…", t, () => {
      this.newPlan = !this.newPlan;
      p.importError = "";
      p.draftError = "";
      if (!this.newPlan) this.keys.focus();
      this.redraw = true;
    });
    const head = h_flex().w_full().flex_none().gap(6).items_center().child(open);
    if (!this.newPlan) return [head];
    const tab = (id, label) => this.button(`from-${id}`, label, t, () => {
      this.planFrom = id;
      this.redraw = true;
    }, this.planFrom === id);
    head.child(div().flex_1()).child(tab("describe", "Describe it")).child(tab("file", "Import file"));
    const body = v_flex().w_full().flex_none().gap(8);
    return [head, body.children(this.planFrom === "file" ? this.renderImport(t) : this.renderDraft(t))];
  }

  renderImport(t) {
    const p = this.panel;
    return [
      this.note("Files a plan document (JSON: name, slug, and nodes with key, type, title, requires) at the top level. Nothing is run.", t.muted),
      this.field("plan", t),
      h_flex().w_full().flex_none().justify_end().gap(8)
        .child(this.button("choose", "Choose file…", t, () => this.choose()))
        .child(this.button("import", p.importing ? "Importing…" : "Import", t, async () => {
          if (await p.importPlan(this.value("plan"))) {
            this.newPlan = false;
            this.inputs.plan.set_value("");
            this.keys.focus();
          }
          this.redraw = true;
        }, true)),
      ...(p.importError ? [this.note(p.importError, t.blocked)] : []),
    ];
  }

  area(key, height, t) {
    const state = this.areas[key];
    if (!state) return div();
    return Textarea.new(state).h(height).w_full().flex_none().px(8).py(4).rounded(6).border(1).border_color(t.input).bg(t.background).text_color(t.foreground);
  }

  /** A description, the planner's progress, what it drafted, and what to do with it. */
  renderDraft(t) {
    const p = this.panel;
    const d = p.draft;
    const error = p.draftError ? [this.note(p.draftError, t.blocked)] : [];
    const actions = () => h_flex().w_full().flex_none().justify_end().gap(8);
    const cancel = (label) => this.button("plan-cancel", p.draftBusy === "cancel" ? "Cancelling…" : label, t, async () => {
      await p.planCancel();
      this.redraw = true;
    });
    // Enter in the box makes a new line: only this button starts a model.
    if (!d) {
      return [
        this.area("prompt", 110, t),
        this.note(COSTS, t.muted),
        actions().child(this.button("plan-start", p.draftBusy === "start" ? "Starting…" : "Draft plan", t, async () => {
          if (await p.planStart(this.areas.prompt.value())) this.areas.changes.set_value("");
          this.redraw = true;
        }, true)),
        ...error,
      ];
    }
    const view = d.view;
    if (!view) return [this.note("Reading the draft…", t.dim), actions().child(cancel("Discard")), ...error];
    const busy = working(view);
    const out = [
      h_flex().w_full().flex_none().gap(8).items_center()
        .child(div().flex_1().min_w(0).truncate().text_size(14).font_semibold().child(view.name)),
      this.note(stateLine(view), busy ? t.ansi3 : view.state === "failed" ? t.blocked : t.muted),
    ];
    if (view.error) out.push(this.note(view.error, t.blocked));
    if (view.message) out.push(this.note(view.message.replaceAll("**", ""), view.state === "question" ? t.foreground : t.muted));
    if (view.steps.length) {
      out.push(v_flex().id("draft-steps").w_full().flex_none().max_h(220).overflow_y_scroll().p(8).gap(4).rounded(8).border(1).border_color(t.border)
        .children(view.steps.map((s, i) => h_flex().w_full().flex_none().gap(8)
          .child(div().w(20).flex_none().text_color(t.dim).child(String(i + 1)))
          .child(div().flex_1().min_w(0).truncate().child(`${s.type === "gate" ? "◇ " : ""}${s.title || s.key}`))
          .child(div().flex_none().max_w(200).truncate().text_color(t.dim).child(s.requires?.length ? `after ${s.requires.join(", ")}` : "")))));
    }
    const over = ["failed", "cancelled"].includes(view.state);
    if (!busy && !over) {
      out.push(this.area("changes", 52, t));
      out.push(this.note("Sending changes calls the model again.", t.dim));
    }
    if (view.state === "ready") out.push(this.field("draft.folder", t));
    const row = actions().child(cancel(over ? "Start over" : "Cancel draft"));
    if (!busy && !over) {
      row.child(this.button("plan-refine", p.draftBusy === "refine" ? "Sending…" : "Send changes", t, async () => {
        if (await p.planRefine(this.areas.changes.value())) this.areas.changes.set_value("");
        this.redraw = true;
      }));
    }
    if (view.state === "ready") {
      row.child(this.button("plan-accept", p.draftBusy === "accept" ? "Saving…" : "Accept", t, async () => {
        if (await p.planAccept(this.value("draft.folder"))) {
          this.newPlan = false;
          this.areas.prompt.set_value("");
          this.inputs["draft.folder"].set_value("");
          this.keys.focus();
        }
        this.redraw = true;
      }, true));
    }
    out.push(row, ...error);
    return out;
  }

  /** Run: the dispatcher of the chosen plan, and starting or stopping it. */
  renderRun(t) {
    const p = this.panel;
    const why = p.runBlocker();
    if (why) return [this.note(why, t.dim)];
    const run = p.runs[p.selected];
    const out = [];
    const mine = `http://127.0.0.1:${p.lite.port}`;
    if (run?.server) {
      out.push(h_flex().w_full().flex_none().gap(8).items_center()
        .child(div().flex_1().min_w(0).font_semibold().text_color(t.ansi3).child(run.stopping ? "Stopping: running workers finish, no new ones start." : "The dispatcher is running."))
        .child(run.stopping ? div() : this.button("stop", p.runBusy === "stop" ? "Stopping…" : "Stop", t, () => p.stopRun())));
      if (run.server !== mine) out.push(this.note(`Started when Lite was at ${run.server}; it cannot reach Lite there now. Stop it, then run again.`, t.blocked));
    } else if (p.runAsk) {
      // Cancel sits where Run was, so a second click starts nothing.
      out.push(v_flex().w_full().flex_none().gap(6).p(10).rounded(8).border(1).border_color(t.accent).bg(t.raised)
        .child(div().w_full().font_semibold().child(p.runAsk.sentence))
        .child(h_flex().w_full().gap(8)
          .child(this.button("run-no", "Cancel", t, () => p.cancelRun()))
          .child(div().flex_1())
          .child(this.button("run-yes", p.runBusy === "start" ? "Checking and starting…" : "Start workers", t, () => p.startRun(), true))));
    } else {
      out.push(h_flex().w_full().flex_none().gap(6).items_center()
        .child(this.button("run", "Run…", t, () => {
          setShared(FOLDER, this.value("folder"));
          p.askRun(this.workers, this.value("folder"));
        }))
        .child(div().flex_none().text_color(t.muted).child("workers"))
        .children([1, 2, 3].map((n) => this.button(`w-${n}`, String(n), t, () => {
          this.workers = n;
          this.redraw = true;
        }, this.workers === n)))
        .child(div().flex_1().min_w(0).child(this.field("folder", t))));
    }
    if (run?.lines.length) out.push(v_flex().w_full().flex_none().gap(2).text_color(t.muted).children(run.lines.map((l) => div().w_full().child(l))));
    if (run?.error) out.push(this.note(run.error, t.blocked));
    if (p.runError) out.push(this.note(p.runError, t.blocked));
    return out;
  }

  /** Runs the command `make` gives, or shows why not. One at a time: a double click opens one tab. */
  async launch(make) {
    if (this.opening) return;
    this.opening = true;
    this.openError = "";
    this.redraw = true;
    try {
      const plan = await make();
      if (plan?.needsSpace) {
        // Made now, and asked again once the app says it is there (pulse).
        this.awaiting = { make, until: Date.now() + SPACE_MS };
        run("space.new", { machine: "", name: "graphwatch" });
      } else if (plan?.error) this.openError = plan.error;
      else if (plan) {
        // Over the window the tab would open behind this dialog.
        if (props()?.overlay) closeOverlay(props().overlay);
        run(plan.name, plan.args);
      }
    } catch (e) {
      this.openError = String(e?.message ?? e);
    }
    this.opening = false;
    this.redraw = true;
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
    const tree = directory(p.graphs, p.counts, p.closedFolders(), this.filter);
    const cursor = this.cursorIn(tree);
    const rows = tree.map((r) => {
      if (r.kind === "folder") {
        return row(`f-${r.path}`, r.depth)
          .when(cursor === rowKey(r), (el) => el.bg(t.selected))
          .on_click((_e, cx) => this.act(cx, () => {
            this.cursor = rowKey(r);
            return p.toggle(r.path);
          }))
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
        .when(g.id === p.selected, (el) => el.bg(cursor.startsWith("f:") ? t.hover : t.selected))
        .on_click((_e, cx) => this.act(cx, () => {
          this.openError = "";
          this.cursor = rowKey(r);
          return p.select(g.id);
        }))
        .child(div().w(10).flex_none())
        .child(name(graphLabel(g, p.graphs)))
        .when(Boolean(r.where), (el) => el.child(div().flex_none().text_color(t.dim).child(r.where)))
        .child(div().flex_none().text_color(n > 0 ? t.blocked : t.dim).child(mark));
    });
    return [
      this.field("filter", t),
      rows.length
        ? v_flex().id("graphs").w_full().flex_none().max_h(240).overflow_y_scroll().track_scroll(this.list).children(rows)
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
    if (!this.pinned && (item.node || item.type !== "review")) {
      card.child(h_flex().child(this.button(`show-${item.id}`, "Show in plan", t, () => this.show(item))));
    }
    if (view.detail) card.child(div().w_full().text_color(t.muted).child(view.detail));
    if (view.none) card.child(div().w_full().text_color(t.dim).child(view.none));
    else if (p.stale(p.selected)) card.child(div().w_full().text_color(t.dim).child("Not answerable until it is read again."));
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
        .child(this.button("open", "Open", t, () => this.open(), true))
        .child(this.button("terminal", "Terminal view", t, () => this.terminal())),
      h_flex().w_full().flex_none().flex_wrap().gap(10).children(
        stepCounts(p.nodes[graph.id], c?.items).map((s) => h_flex().gap(4)
          .child(div().text_color(t[s.color]).child(s.mark))
          .child(div().text_color(t.muted).child(`${s.n} ${s.label}`)))),
      ...this.renderRun(t),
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

  /** Run and Stop above the drawing. An earlier epoch has neither. */
  renderTabRun(t, read) {
    const p = this.panel;
    if (p.drawing.epoch || read?.data.history) return [this.note("Run and Stop are for the current epoch.", t.dim)];
    // Until Lite is found, its own line says what is wrong.
    if (p.endpoint().id === "lite" && !(p.tools && p.lite?.running)) return [];
    return this.renderRun(t);
  }

  /** The graph tab: run or stop above, the drawing, and under it what can be answered. */
  renderGraphTab(t) {
    const p = this.panel;
    const read = p.snapshot();
    const items = p.counts[p.selected]?.items ?? [];
    const node = read?.data.nodes.find((n) => n.id === this.step);
    // Matched against the list being answered from, which is empty when reading has stopped.
    const listed = { needs_you: items, nodes: read?.data.nodes };
    const mine = node ? itemsFor(listed, node) : [];
    const loose = looseItems(listed, itemsFor);
    const notes = [...this.renderLite(t)];
    if (p.tools && !p.tools.graphwatch) notes.push(this.note("graphwatch was not found on PATH, in ~/.local/bin, ~/go/bin, /usr/local/bin or /opt/homebrew/bin.", t.blocked));
    if (p.graphsError) notes.push(this.note(p.graphsError, t.blocked));
    if (read && (p.graphsError || !p.loaded)) notes.push(this.note("The drawing is the last one read.", t.muted));
    if (p.message) notes.push(this.note(p.message, t.ansi6));
    const cards = [...mine, ...loose].map((item) => this.renderItem(item, t));
    const root = v_flex().id("graph-tab").size_full().bg(t.surface).text_color(t.foreground).text_size(12);
    // Lite's line is only worth its room when something is wrong.
    const quiet = p.lite?.running && !p.graphsError && !p.message && p.tools?.graphwatch;
    if (!quiet && notes.length) root.child(v_flex().id("graph-notes").w_full().flex_none().p(10).gap(6).children(notes));
    const bar = this.renderTabRun(t, read);
    if (bar.length) {
      root.child(v_flex().id("graph-run").w_full().flex_none().max_h(220).overflow_y_scroll()
        .px(10).py(8).gap(6).border_b(1).border_color(t.border).children(bar));
    }
    root.child(div().flex_1().min_h(0).w_full().child(this.graph));
    if (cards.length) {
      root.child(v_flex().id("graph-answers").w_full().flex_none().max_h(300).overflow_y_scroll()
        .p(10).gap(8).border_t(1).border_color(t.border)
        .child(v_flex().w_full().max_w(700).flex_none().gap(8).children(cards)));
    }
    return root;
  }

  render() {
    const t = theme();
    if (this.pinned) return this.renderGraphTab(t);
    const p = this.panel;
    const all = totals(p.graphs, p.counts);
    const badge = !p.loaded ? "" : `${all.needs} need${all.needs === 1 ? "s" : ""} you${all.read < all.of ? ` · read ${all.read} of ${all.of} graphs` : ""}`;
    const body = v_flex().id("graphwatch").track_focus(this.keys).on_key_down((e, cx) => this.onKey(e, cx)).size_full().overflow_y_scroll().p(12).gap(8).bg(t.surface).text_color(t.foreground).text_size(12)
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
    body.children(this.renderNewPlan(t));
    if (this.planning()) return body;
    return body.children(this.renderGraphs(t)).children(this.renderSelected(t));
  }
}
