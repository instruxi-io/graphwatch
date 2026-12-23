// Graph Watch: the endpoints, the graphs, what waits on you, and Start Lite.
// Opened with props `{view: "graph", …}` it is instead the graph tab: one plan
// drawn natively, with the same cards and the same confirm to answer it.
// All plan data comes from the `graphwatch` command line (--json), which holds
// the sign-in and the needs-you rules; this file only draws and presses.

import { View, div } from "gpui-kit";
import { v_flex, h_flex, InputState, Input, TextareaState, Textarea, ScrollHandle } from "gpui-base";
import {
  exec, hc, readTextFile, pickFiles, pickFolder, shared, setShared, theme, settings, checking, props, closeOverlay, run, spaces, panes, window,
} from "herdr";
import { Panel } from "./panel.js";
import { COSTS, working, stateLine } from "./draft.js";
import { POLL_MS, itemView, stepCounts, stepLookOf, directory, listKey, rowKey, graphLabel, graphTag, planName, totals, shown, ownTab, looseItems, tabKey, isGraphTab, mayRead } from "./model.js";
import { PlanGraph } from "./graph.js";
import { reducedMotion, markOn } from "./motion.js";
import { folderUse, stopWords } from "./run.js";
import { viewId, wantsTimeline } from "./graph-views.js";
import { itemsFor } from "./graph-layout.js";
import { button, pill, stepSections } from "./cards.js";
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
const NARROW = 720; // under this the panel is one column
const LIST = 300; // the plan list's width beside the chosen plan
const STEPS_LISTED = 80;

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
    this.width = 1100;
    this.detail = false; // narrow: the chosen plan is on screen, not the list
    this.menu = false; // the endpoint menu
    this.focus = null; // asked for and not yet shown
    this.focused = 0;
    this.keys = cx.focus_handle();
    this.modalKeys = cx.focus_handle();
    this.asked = ""; // the question the dialog is showing
    this.browsing = false;
    this.pickError = "";
    this.list = ScrollHandle.new();
    this.cursor = ""; // the row the keys are on
    this.tookKeys = false;
    this.pulses = 0;
    this.still = false;
    this.askGen = 0; // which dialog, so each one fades in afresh
    this.askFrom = false;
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
      this.stepChanged = true;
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
    cx.spawn(async () => {
      if (!(await reducedMotion(host.exec))) return;
      this.still = true;
      this.drawnText = null;
      this.redraw = true;
    });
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
    this.focusAsk();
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
    if (this.stepChanged) {
      this.stepChanged = false;
      cx.spawn(async (cx) => {
        await this.panel.showStep(this.step);
        this.flush(cx);
      });
    }
    // Nor does what is typed into the run question change its sentence by itself.
    if (this.panel.runAsk) this.panel.updateRun(this.workers, this.value("folder"));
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
    const drawn = read && `${read.text}\u0000${history?.text ?? ""}\u0000${history?.error ?? ""}\u0000${JSON.stringify(this.panel.drawing)}\u0000${JSON.stringify(this.panel.step)}\u0000${JSON.stringify(this.toolbar())}`;
    if (read && (drawn !== this.drawnText || this.focus)) {
      this.drawnText = drawn;
      const focus = this.focus ? this.focusStep(read.data) : null;
      this.focus = null;
      this.graph.set_props({
        still: this.still,
        snapshot: read.data, onSelect: this.onStep, onView: this.onView, onDraw: this.onDraw, view: this.mode, focus,
        folds: this.panel.drawing,
        timeline: history?.data ?? null, timelineError: history?.error ?? "",
        actions: this.toolbar(), stepInfo: this.panel.step,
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
    for (const [key, label] of [["add.name", "name"], ["add.base", "https://gateway.example.com"], ["add.key", "key file (optional)"], ["filter", "Filter graphs"], ["plan", "/path/to/plan.json"], ["draft.folder", "folder to save in (optional), e.g. Work/Releases"], ["folder", "folder holding your repo checkouts (required)"]]) {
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
    // The list is behind a dialog: its keys do nothing.
    if (this.asking()) return;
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

  /** Which question is open over the view: "run", "epoch", "confirm" or "". */
  asking() {
    const p = this.panel;
    return p.runAsk ? "run" : p.epochAsk ? "epoch" : p.confirm ? "confirm" : "";
  }

  /** The dialog takes the keyboard when it opens, so Esc reaches it, and gives it back. */
  focusAsk() {
    const asked = this.asking();
    if (asked === this.asked) return;
    this.asked = asked;
    this.pickError = "";
    if (asked) this.modalKeys.focus();
    else if (!this.pinned) this.keys.focus();
  }

  cancelAsk() {
    if (this.panel.confirm) this.panel.cancel();
    else this.panel.cancelRun();
    this.redraw = true;
  }

  /** The system's folder or file picker, into a field. The field can still be typed in. */
  async browse(key, folder) {
    if (this.browsing) return;
    this.browsing = true;
    this.pickError = "";
    try {
      const picked = folder
        ? await pickFolder({ prompt: "Folder holding your repo checkouts" })
        : (await pickFiles({ prompt: "Key file", multiple: false }))?.[0];
      if (picked) {
        this.inputs[key].set_value(picked);
        if (this.panel.epochAsk) this.panel.epochAsk.why = "";
      }
    } catch (e) {
      this.pickError = `No picker here (${String(e?.message ?? e)}): type the path.`;
    }
    this.browsing = false;
    this.redraw = true;
  }

  pathField(key, folder, t) {
    return h_flex().w_full().flex_none().gap(8).items_center()
      .child(div().flex_1().min_w(0).child(this.field(key, t)))
      .child(this.button(`browse-${key}`, "Browse…", t, () => this.browse(key, folder)));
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

  button(id, label, t, onClick, primary = false, more = {}) {
    return button(id, label, t, (cx) => this.act(cx, onClick), { primary, ...more });
  }

  field(key, t) {
    const state = this.inputs[key];
    if (!state) return div();
    return Input.new(state).h(28).w_full().px(8).items_center().rounded(6).border(1).border_color(t.input).bg(t.background).text_color(t.foreground);
  }

  note(text, color) {
    return div().w_full().flex_none().text_color(color).child(text);
  }

  /** The endpoints as one small menu: its button, and under the header its list when open. */
  endpointButton(t) {
    const p = this.panel;
    const e = p.endpoint();
    const dot = e.kind !== "lite" ? "" : p.lite?.running ? "● " : "○ ";
    const name = e.id === "lite" ? "Lite" : e.name;
    return this.button("ep-menu", `${dot}${name} ${this.menu ? "▴" : "▾"}`, t, () => {
      this.menu = !this.menu;
      this.adding = false;
      this.addError = "";
      this.redraw = true;
    }, false, { small: true });
  }

  renderEndpoints(t) {
    const p = this.panel;
    if (!this.menu) return [];
    const e = p.endpoint();
    const rows = p.endpoints().map((x) => h_flex().id(`ep-${x.id}`).w_full().h(26).px(8).gap(8).items_center().rounded(6)
      .cursor_pointer().hover((s) => s.bg(t.hover))
      .when(x.id === e.id, (el) => el.bg(t.selected))
      .on_click((_e, cx) => this.act(cx, () => {
        this.menu = false;
        setShared(LAST, x.id);
        this.redraw = true;
        return p.setEndpoint(x.id);
      }))
      .child(div().flex_none().child(x.name))
      .child(div().flex_1().min_w(0).truncate().text_color(t.dim).child(x.base ?? "")));
    const menu = v_flex().w_full().flex_none().gap(2).p(8).rounded(10).border(1).border_color(t.border).bg(t.raised).children(rows);
    if (e.id === "hosted") menu.child(this.note("graphwatch's own server and sign-in (run `graphwatch login` once).", t.dim));
    if (e.id === "lite" && p.lite?.running) menu.child(this.note(`Lite is running on port ${p.lite.port}.`, t.dim));
    const tail = h_flex().w_full().gap(8).justify_end();
    if (!["lite", "hosted"].includes(e.id)) tail.child(this.button("ep-remove", `Remove ${e.name}`, t, () => p.removeEndpoint(e.id)));
    tail.child(this.button("ep-add", this.adding ? "Cancel" : "Add…", t, () => {
      this.adding = !this.adding;
      this.addError = "";
      this.redraw = true;
    }));
    menu.child(tail);
    if (this.adding) {
      menu.child(v_flex().w_full().flex_none().gap(4)
        .child(this.field("add.name", t))
        .child(this.field("add.base", t))
        .child(this.pathField("add.key", false, t))
        .when(Boolean(this.pickError), (el) => el.child(this.note(this.pickError, t.blocked)))
        .child(h_flex().gap(8).items_center()
          .child(this.button("ep-save", "Save endpoint", t, () => {
            this.addError = p.addEndpoint({ name: this.value("add.name"), base: this.value("add.base"), keyFile: this.value("add.key") });
            if (!this.addError) {
              this.adding = false;
              this.menu = false;
              setShared(LAST, p.endpointId);
              for (const k of ["add.name", "add.base", "add.key"]) this.inputs[k].set_value("");
            }
            this.redraw = true;
          }, true))
          .child(div().flex_1().text_color(t.blocked).child(this.addError))));
    }
    return [menu];
  }

  /** Only when something is wrong: a running Lite says nothing here. */
  renderStatus(t) {
    const p = this.panel;
    const out = [];
    if (p.endpoint().kind === "lite" && !p.lite) out.push(this.note("Looking for Graph Watch Lite…", t.dim));
    else if (p.endpoint().kind === "lite" && !p.lite.running) {
      out.push(this.note(p.lite.reason, t.muted));
      if (p.tools?.gwlite) {
        out.push(h_flex().child(this.button("start", p.starting ? "Starting…" : "Start Lite", t, () => p.startLite(), true)));
      } else {
        out.push(this.note("gwlite was not found on PATH, in ~/.local/bin, ~/go/bin or the Graph Watch Lite app. Install Graph Watch Lite to start it here.", t.blocked));
      }
      if (p.startError) out.push(this.note(p.startError, t.blocked));
    }
    if (p.tools && !p.tools.graphwatch) {
      out.push(this.note("graphwatch was not found on PATH, in ~/.local/bin, ~/go/bin, /usr/local/bin or /opt/homebrew/bin.", t.blocked));
      out.push(this.note("Install it with `go install github.com/instruxi-io/graphwatch@latest`, or take a binary from github.com/instruxi-io/graphwatch/releases. This panel finds it on its next look.", t.muted));
    }
    if (p.graphsError) out.push(this.note(p.graphsError, t.blocked));
    return out;
  }

  /** The graphs as the Lite app's explorer shows them: folders that open and close, graphs inside. */
  renderGraphs(t) {
    const p = this.panel;
    if (p.loaded && p.graphs.length === 0) return [this.note("No graphs on this endpoint.", t.dim)];
    if (!p.graphs.length) return [];
    const needing = (n) => (n > 0 ? String(n) : "");
    const row = (id, depth) => h_flex().id(id).w_full().flex_none().h(28).pr(8).pl(6 + 12 * depth).gap(6).items_center()
      .rounded(8).cursor_pointer().hover((s) => s.bg(t.hover));
    const name = (text) => div().flex_1().min_w(0).truncate().child(text);
    const count = (n) => div().flex_none().text_color(t.blocked).font_semibold().child(needing(n));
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
          .child(count(r.needs))
          .child(div().flex_none().text_color(t.dim).child(`${r.count}${r.partial ? " …" : ""}`));
      }
      const g = r.graph;
      const c = p.counts[g.id];
      const n = c?.items?.length;
      const el = row(`g-${g.id}`, r.depth)
        .when(g.id === p.selected, (x) => x.bg(cursor.startsWith("f:") ? t.hover : t.selected))
        .on_click((_e, cx) => this.act(cx, () => {
          this.openError = "";
          this.cursor = rowKey(r);
          this.newPlan = false;
          this.detail = true;
          this.redraw = true;
          return p.select(g.id);
        }))
        .child(div().w(10).flex_none())
        .child(name(g.name))
        .when(Boolean(graphTag(g, p.graphs)), (x) => x.child(div().flex_none().text_color(t.dim).child(graphTag(g, p.graphs))))
        .when(Boolean(r.where), (x) => x.child(div().flex_none().text_color(t.dim).child(r.where)));
      if (c?.error) el.child(div().flex_none().text_color(t.blocked).child("?"));
      else el.child(n === undefined ? div().flex_none().text_color(t.dim).child("…") : count(n));
      return el;
    });
    return [rows.length
      ? v_flex().id("graphs").w_full().flex_1().min_h(0).gap(1).overflow_y_scroll().track_scroll(this.list).children(rows)
      : this.note(`No graph matches "${this.filter.trim()}".`, t.dim)];
  }

  /** The left column: the filter and New plan above the tree. */
  renderList(t) {
    const p = this.panel;
    const canPlan = p.endpoint().id === "lite" && Boolean(p.lite?.running && p.tools?.gwlite);
    const head = h_flex().w_full().flex_none().gap(6).items_center()
      .child(div().flex_1().min_w(0).child(p.graphs.length ? this.field("filter", t) : div()));
    if (canPlan) {
      head.child(this.button("new", this.newPlan ? "Close" : p.draft ? "+ Draft" : "+ New", t, () => {
        this.newPlan = !this.newPlan;
        this.detail = true;
        p.importError = "";
        p.draftError = "";
        if (!this.newPlan) this.keys.focus();
        this.redraw = true;
      }));
    }
    return v_flex().h_full().min_h(0).gap(8).p(12).child(head).children(this.renderGraphs(t));
  }

  /** The right side while a plan is being made. */
  renderNewPlan(t) {
    const tab = (id, label) => this.button(`from-${id}`, label, t, () => {
      this.planFrom = id;
      this.redraw = true;
    }, this.planFrom === id);
    return v_flex().id("new-plan").size_full().overflow_y_scroll().p(16).gap(10)
      .child(h_flex().w_full().flex_none().gap(8).items_center()
        .child(div().flex_1().text_size(18).font_semibold().child("New plan"))
        .child(tab("describe", "Describe it")).child(tab("file", "Import file")))
      .children(this.planFrom === "file" ? this.renderImport(t) : this.renderDraft(t));
  }

  /** A card as the app draws what needs you: a titled mark, what is asked, the answers. */
  renderItem(item, t) {
    const p = this.panel;
    const view = itemView(item);
    const asking = p.confirm?.item === item.id;
    const gate = item.type === "gate";
    const heading = gate ? (view.kind === "held gate" ? "Held gate" : "Needs your decision")
      : item.type === "held" ? "Held" : "Needs review";
    const sub = [item.node || "the graph", gate ? (view.kind === "held gate" ? "decided, and not to go on" : "every prerequisite is done") : view.kind.replace(/_/g, " ")];
    const head = h_flex().w_full().gap(10).items_start()
      .child(div().flex_none().text_size(16).text_color(t.ansi3).child(gate ? "◇" : item.type === "held" ? "◫" : "◈"))
      .child(v_flex().flex_1().min_w(0).gap(2)
        .child(div().w_full().truncate().text_size(14).font_semibold().child(heading))
        .child(div().w_full().truncate().text_color(t.dim).child(sub.join(" · "))));
    if (!this.pinned && (item.node || item.type !== "review")) {
      head.child(this.button(`show-${item.id}`, "Show in plan", t, () => this.show(item), false, { small: true }));
    }
    const card = v_flex().w_full().flex_none().gap(10).p(14).rounded(16).border(1).border_color(asking ? t.accent : t.input).bg(t.raised)
      .child(head)
      .child(div().w_full().text_size(13).child(view.title));
    if (view.detail) card.child(div().w_full().text_color(t.muted).child(view.detail));
    if (view.none) card.child(div().w_full().text_color(t.dim).child(view.none));
    else if (p.stale(p.selected)) card.child(div().w_full().text_color(t.dim).child("Not answerable until it is read again."));
    else {
      for (const f of view.fields) card.child(this.field(`${item.id}.${f.name}`, t));
      const answers = view.buttons.map((word, i) => this.button(`a-${item.id}-${i}`, word, t, () => {
        const values = Object.fromEntries(view.fields.map((f) => [f.name, this.value(`${item.id}.${f.name}`)]));
        p.ask(item, word, values);
      }, i === 0, { wide: gate }));
      card.child((gate ? v_flex() : h_flex().flex_wrap()).w_full().gap(8).children(answers));
    }
    if (p.errors[item.id]) card.child(div().w_full().text_color(t.blocked).child(p.errors[item.id]));
    return card;
  }

  /** How many workers, and where: asked in the question, not kept on the bar. */
  runChoices(t) {
    return [
      h_flex().w_full().gap(6).items_center()
        .child(div().flex_none().text_color(t.muted).child("Workers"))
        .children([1, 2, 3].map((n) => this.button(`w-${n}`, String(n), t, () => {
          this.workers = n;
          this.panel.updateRun(n, this.value("folder"));
          this.redraw = true;
        }, this.workers === n, { small: true }))),
      div().w_full().text_color(t.muted).child("Folder"),
      this.pathField("folder", true, t),
      ...(this.pickError ? [this.note(this.pickError, t.blocked)] : []),
    ];
  }

  /** The folder that was probably meant, offered after one could not be created. */
  suggestion(c, t) {
    if (!c.suggest) return [];
    return [h_flex().w_full().flex_wrap().gap(8).items_center()
      .child(div().child(`Did you mean ${c.suggest}?`))
      .child(this.button("use-suggest", "Use it", t, () => {
        this.inputs.folder.set_value(c.suggest);
        if (this.panel.runAsk === c) this.panel.updateRun(this.workers, c.suggest);
        c.suggest = "";
        this.panel.runError = "";
        this.redraw = true;
      }, false, { small: true }))];
  }

  /** The open question as a dialog over the dimmed view, or null. No key confirms it. */
  renderModal(t) {
    const body = this.panel.confirm ? this.renderConfirm(t) : this.renderAsk(t);
    if (!body) {
      this.askShown = false;
      return null;
    }
    if (!this.askShown) {
      this.askShown = true;
      this.askGen++;
      this.askFrom = !this.still;
    }
    // Stopped here, a press or a wheel does not reach the list or drawing underneath.
    const hold = (_e, cx) => cx.stop_propagation();
    return div().id("ask").absolute().inset_0().track_focus(this.modalKeys)
      .on_mouse_down("left", hold).on_mouse_down("right", hold).on_scroll_wheel(hold)
      .on_key_down((e, cx) => {
        if (e.key !== "escape") return;
        cx.stop_propagation();
        this.act(cx, () => this.cancelAsk());
      })
      // Never faded in from nothing: a background window may not advance it, and
      // the dialog would block the view unseen.
      .child(div().absolute().inset_0().bg(t.background).opacity(0.75))
      .child(v_flex().id(`lift-${this.askGen}`).absolute().left(0).top(this.askFrom ? 14 : 0).w_full().h_full()
        .items_center().justify_center().p(16)
        .transition("top", { duration: 200, easing: "ease-out" })
        .child(v_flex().id("modal").w_full().max_w(480).max_h_full().overflow_y_scroll()
          .rounded(16).border(1).border_color(t.accent).bg(t.raised).child(body)));
  }

  /** The answer about to be sent, said in full. */
  renderConfirm(t) {
    const p = this.panel;
    const c = p.confirm;
    const stale = p.stale(c.graph);
    const out = v_flex().w_full().flex_none().gap(12).p(16)
      .child(div().w_full().text_size(14).font_semibold().child("Confirm"))
      .child(div().w_full().child(c.sentence));
    if (stale) out.child(div().w_full().text_color(t.dim).child("Not answerable until it is read again."));
    if (p.errors[c.item]) out.child(div().w_full().text_color(t.blocked).child(p.errors[c.item]));
    const row = h_flex().w_full().justify_end().gap(8).child(this.button("confirm-no", "Cancel", t, () => p.cancel()));
    if (!stale) row.child(this.button("confirm-yes", p.answering ? "Sending…" : "Confirm", t, () => p.answer(), true));
    return out.child(row);
  }

  /** The question before workers or a new epoch, or null. */
  renderAsk(t) {
    const p = this.panel;
    const card = () => v_flex().w_full().flex_none().gap(10).p(16);
    const go = () => {
      setShared(FOLDER, this.value("folder"));
      return { workers: this.workers, folder: this.value("folder") };
    };
    if (p.runAsk) {
      const c = p.runAsk;
      return card()
        .child(div().w_full().text_size(14).font_semibold().child("Run this plan"))
        .children(this.runChoices(t))
        .child(div().w_full().child(c.sentence))
        .when(Boolean(c.why), (el) => el.child(div().w_full().text_color(t.ansi3).child(c.why)))
        .when(Boolean(p.runError), (el) => el.child(div().w_full().text_color(t.blocked).child(p.runError)))
        .children(this.suggestion(c, t))
        .child(h_flex().w_full().gap(8)
          .child(this.button("run-no", "Cancel", t, () => p.cancelRun()))
          .child(div().flex_1())
          .child(this.button("run-yes", p.runBusy === "start" ? "Checking and starting…" : "Start workers", t, () => {
            const { workers, folder } = go();
            p.updateRun(workers, folder);
            return p.startRun();
          }, true, { off: Boolean(c.why) })));
    }
    if (p.epochAsk) {
      const c = p.epochAsk;
      const canRun = !p.runBlocker();
      const out = card()
        .child(div().w_full().text_size(14).font_semibold().child("New epoch"))
        .child(div().w_full().child(c.sentence));
      if (c.lost.length) {
        out.child(div().w_full().text_color(t.ansi3).child("Set aside by this:"))
          .children(c.lost.slice(0, 5).map((l) => div().w_full().text_color(t.muted).child(`• ${l}`)));
      }
      if (canRun) {
        out.children(this.runChoices(t))
          .child(div().w_full().text_color(t.muted).child(
            `“New epoch and run” also starts up to ${this.workers} model worker${this.workers === 1 ? "" : "s"}, which costs real money until the plan finishes or you stop it. ${folderUse("the folder below (created if it does not exist)")} Workers run commands and change files, and may push branches and open pull requests.`));
      }
      if (c.why) out.child(div().w_full().text_color(t.ansi3).child(c.why));
      if (p.runError) out.child(div().w_full().text_color(t.blocked).child(p.runError));
      out.children(this.suggestion(c, t));
      const busy = p.runBusy === "epoch" || p.runBusy === "start";
      const row = h_flex().w_full().flex_wrap().gap(8)
        .child(this.button("epoch-no", "Cancel", t, () => p.cancelRun()))
        .child(div().flex_1())
        .child(this.button("epoch-yes", busy ? "Starting…" : "New epoch only", t, () => p.startEpoch()));
      if (canRun) row.child(this.button("epoch-run", "New epoch and run", t, () => p.startEpoch({ run: true, ...go() }), true));
      return out.child(row);
    }
    return null;
  }

  /** Run, Stop and New epoch as they stand, for the graph tab's header. */
  toolbar() {
    const p = this.panel;
    const read = this.pinned && p.snapshot();
    if (!read || p.drawing.epoch || read.data.history) return null;
    // Pressed in the drawing, whose context would redraw only the drawing: the
    // clock flushes with ours, so the question over the tab appears at once.
    const act = (work) => (cx) => cx.spawn(async () => {
      await work();
      this.redraw = true;
    });
    const run = p.runs[p.selected];
    const list = [];
    if (!p.epochBlocker() && !run?.server) {
      list.push({ id: "epoch-new", label: p.runBusy === "preview" ? "Reading…" : "New epoch…", on: act(() => p.askEpoch()) });
    }
    if (run?.server) {
      if (!run.stopping) list.push({ id: "stop", label: p.runBusy === "stop" ? "Stopping…" : stopWords(run.lines).label, on: act(() => p.stopRun()) });
    } else if (!p.runBlocker()) {
      list.push({ id: "run", label: "Run…", primary: true, on: act(() => this.askRun()) });
    }
    return { note: run?.server ? (run.stopping ? stopWords(run.lines).waiting : "Dispatcher running") : "", list };
  }

  askRun() {
    this.panel.askRun(this.workers, this.value("folder"));
    this.redraw = true;
  }

  /** The dispatcher of the chosen plan: what it says, and what is wrong. */
  runLines(t) {
    const p = this.panel;
    const run = p.runs[p.selected];
    const out = [];
    if (run?.server) {
      out.push(this.note(run.stopping ? stopWords(run.lines).waiting : "The dispatcher is running.", t.ansi3));
    }
    if (run?.other) out.push(this.note(`A dispatcher for a plan of this name works ${run.other}, not this Lite. It is not stopped from here.`, t.dim));
    if (run?.lines.length) out.push(v_flex().w_full().flex_none().gap(2).text_color(t.muted).children(run.lines.map((l) => div().w_full().child(l))));
    if (run?.error) out.push(this.note(run.error, t.blocked));
    const worked = Object.entries(run?.worked ?? {});
    if (worked.length) {
      // Closed until asked for: the paths are long and would crowd out the drawing.
      const open = this.workedOpen;
      out.push(h_flex().w_full().flex_none().child(this.button("worked", `${open ? "▾" : "▸"} Where steps were worked (${worked.length})`, t, () => {
        this.workedOpen = !this.workedOpen;
        this.redraw = true;
      })));
      if (open) {
        out.push(v_flex().w_full().flex_none().gap(2).text_color(t.muted)
          .children(worked.slice(-5).map(([key, w]) => div().w_full().child(`${key}: ${w.cwd}${w.scratch ? " (scratch)" : ""}`)))
          .when(worked.length > 5, (el) => el.child(div().child(`and ${worked.length - 5} more, on each step`))));
      }
    }
    if (p.runError) out.push(this.note(p.runError, t.blocked));
    return out;
  }

  /** Pinned under the chosen plan: the question, or Run or Stop and New epoch. */
  renderRunBar(t) {
    const p = this.panel;
    const bar = v_flex().id("run-bar").w_full().flex_none().max_h(380).overflow_y_scroll()
      .px(16).py(10).gap(8).border_t(1).border_color(t.border).children(this.runLines(t));
    const why = p.runBlocker();
    if (why) bar.child(this.note(why, t.dim));
    const run = p.runs[p.selected];
    const row = h_flex().w_full().flex_none().gap(8).items_center().justify_end();
    if (run?.server) {
      if (!run.stopping) row.child(this.button("stop", p.runBusy === "stop" ? "Stopping…" : stopWords(run.lines).label, t, () => p.stopRun()));
    } else {
      if (!p.epochBlocker()) row.child(this.button("epoch-new", p.runBusy === "preview" ? "Reading…" : "New epoch…", t, () => p.askEpoch()));
      if (!why) row.child(this.button("run", "Run…", t, () => this.askRun(), true));
    }
    return bar.child(row);
  }

  renderSteps(graph, t) {
    const p = this.panel;
    const nodes = p.nodes[graph.id] ?? [];
    if (!nodes.length) return [];
    const held = Object.fromEntries((p.counts[graph.id]?.items ?? []).filter((i) => i.held_why).map((i) => [i.id, i.held_why]));
    const rows = nodes.slice(0, STEPS_LISTED).map((n) => {
      const look = stepLookOf(n, held[n.id]);
      const open = p.wantsStep === n.id;
      const head = h_flex().id(`row-${n.id}`).w_full().flex_none().h(30).px(10).gap(8).items_center().cursor_pointer()
        .hover((s) => s.bg(t.hover))
        .on_click((_e, cx) => this.act(cx, () => p.showStep(open ? "" : n.id)))
        .child(markOn(div().w(14).flex_none().text_color(t[look.color]), look.mark, this.still, nodes.length))
        .child(div().flex_1().min_w(0).truncate().child(String(n.title || n.key || n.id)))
        .child(div().flex_none().text_color(t.dim).child(look.label));
      if (!open) return head;
      return v_flex().w_full().flex_none().rounded(14).border(1).border_color(t.input)
        .child(head)
        .child(v_flex().w_full().gap(10).px(12).pb(12)
          .child(h_flex().gap(8).items_center().child(pill(look.label, t[look.color]))
            .child(div().text_color(t.dim).child(`${n.key ?? n.id} · ${n.type ?? "task"}`)))
          .children(stepSections(t, p.step?.id === n.id ? p.step : null)));
    });
    if (nodes.length > STEPS_LISTED) rows.push(this.note(`and ${nodes.length - STEPS_LISTED} more: Open draws them all.`, t.dim));
    return [this.label(`Steps · ${nodes.length}`, t), v_flex().w_full().flex_none().gap(2).children(rows)];
  }

  label(text, t) {
    return div().w_full().flex_none().text_size(10).font_semibold().text_color(t.dim).child(text.toUpperCase());
  }

  /** The right column: the chosen plan, what needs you, its steps, and Run at the bottom. */
  renderSelected(t) {
    const p = this.panel;
    const graph = p.graphs.find((g) => g.id === p.selected);
    if (!graph) return v_flex().size_full().p(16).child(this.note(p.graphs.length ? "Choose a plan." : "", t.dim));
    const c = p.counts[graph.id];
    const counts = stepCounts(p.nodes[graph.id], c?.items);
    const total = counts.reduce((n, s) => n + s.n, 0);
    const done = counts.find((s) => s.label === "done")?.n ?? 0;
    const head = v_flex().w_full().flex_none().gap(8).px(16).py(12).border_b(1).border_color(t.border)
      .child(h_flex().w_full().flex_wrap().gap(8).items_center()
        .child(v_flex().flex_1().min_w(160)
          .when(Boolean(graph.folder), (el) => el.child(div().w_full().truncate().text_color(t.dim).child(graph.folder)))
          .child(div().w_full().truncate().text_size(18).font_semibold().child(graphLabel(graph, p.graphs))))
        .child(this.button("open", "Open", t, () => this.open(), true))
        .child(this.button("terminal", "Terminal view", t, () => this.terminal())));
    if (total) {
      head.child(div().w_full().h(5).rounded(3).bg(t.border).overflow_hidden()
        .child(div().id(`done-${graph.id}`).h_full().rounded(3).bg(t.ansi6).transition("width", { duration: 400, easing: "ease-out" }).w(Math.max(0, Math.round((this.width - (this.width < NARROW ? 0 : LIST) - 32) * done / total)))))
        .child(h_flex().w_full().flex_wrap().gap(12).children(counts.map((s) => h_flex().flex_none().gap(4)
          .child(markOn(div().text_color(t[s.color]), s.mark, this.still, p.nodes[graph.id]?.length))
          .child(div().text_color(t.muted).child(`${s.n} ${s.label}`)))));
    }
    const body = v_flex().id("plan-body").w_full().flex_1().min_h(0).overflow_y_scroll().px(16).py(12).gap(10);
    if (this.openError) body.child(this.note(this.openError, t.blocked));
    if (p.message) body.child(this.note(p.message, t.ansi6));
    if (c?.error) body.child(this.note(c.error, t.blocked));
    if (c?.items) {
      body.child(this.label(c.items.length ? `Needs you · ${c.items.length}` : "Nothing needs you", t));
      body.children(c.items.map((item) => this.renderItem(item, t)));
    }
    body.children(this.renderSteps(graph, t));
    return v_flex().size_full().min_h(0).child(head).child(body).child(this.renderRunBar(t));
  }

  /** The graph tab: the drawing with Run in its header, and under it what can be answered. */
  renderGraphTab(t) {
    const p = this.panel;
    const read = p.snapshot();
    const items = p.counts[p.selected]?.items ?? [];
    const node = read?.data.nodes.find((n) => n.id === this.step);
    // Matched against the list being answered from, which is empty when reading has stopped.
    const listed = { needs_you: items, nodes: read?.data.nodes };
    const mine = node ? itemsFor(listed, node) : [];
    const loose = looseItems(listed, itemsFor);
    const notes = this.renderStatus(t);
    if (read && (p.graphsError || !p.loaded)) notes.push(this.note("The drawing is the last one read.", t.muted));
    if (p.message) notes.push(this.note(p.message, t.ansi6));
    const cards = [...mine, ...loose].map((item) => this.renderItem(item, t));
    const root = v_flex().id("graph-tab").size_full().bg(t.surface).text_color(t.foreground).text_size(12);
    if (notes.length) root.child(v_flex().id("graph-notes").w_full().flex_none().p(10).gap(6).children(notes));
    root.child(div().flex_1().min_h(0).w_full().child(this.graph));
    const lines = p.drawing.epoch || read?.data.history ? [] : this.runLines(t);
    if (lines.length) {
      root.child(v_flex().id("graph-run").w_full().flex_none().max_h(380).overflow_y_scroll()
        .p(10).gap(8).border_t(1).border_color(t.border)
        .child(v_flex().w_full().max_w(700).flex_none().gap(8).children(lines)));
    }
    if (cards.length) {
      root.child(v_flex().id("graph-answers").w_full().flex_none().max_h(300).overflow_y_scroll()
        .p(10).gap(8).border_t(1).border_color(t.border)
        .child(v_flex().w_full().max_w(700).flex_none().gap(8).children(cards)));
    }
    const modal = this.renderModal(t);
    if (modal) root.child(modal);
    return root;
  }

  render(cx) {
    // One timer turns a dialog's starting place into its resting one.
    if (this.askFrom && this.armed !== this.askGen) {
      this.armed = this.askGen;
      cx.timer.after(40, (cx) => { this.askFrom = false; cx.notify(); });
    }
    const t = theme();
    if (this.pinned) return this.renderGraphTab(t);
    const p = this.panel;
    const all = totals(p.graphs, p.counts);
    const badge = !p.loaded ? "" : `${all.needs} need${all.needs === 1 ? "s" : ""} you${all.read < all.of ? ` · read ${all.read} of ${all.of} graphs` : ""}`;
    const narrow = this.width < NARROW;
    const right = this.planning() ? this.renderNewPlan(t) : this.renderSelected(t);
    const header = h_flex().w_full().flex_none().items_center().gap(10).px(12).py(10).border_b(1).border_color(t.border);
    if (narrow && this.detail) {
      header.child(this.button("back", "← Plans", t, () => {
        this.detail = false;
        this.newPlan = false;
        this.redraw = true;
      }, false, { small: true }));
    }
    header.child(div().flex_none().text_size(15).font_semibold().child("Graph Watch"))
      .child(this.endpointButton(t))
      .child(div().flex_1())
      .child(div().min_w(0).truncate().text_color(all.needs > 0 ? t.blocked : t.dim).child(badge))
      .when(Boolean(props()?.overlay), (el) => el.child(this.button("close", "✕", t, () => closeOverlay(props().overlay), false, { small: true })));
    const root = v_flex().id("graphwatch").track_focus(this.keys).on_key_down((e, cx) => this.onKey(e, cx)).size_full().min_h(0)
      .bg(t.surface).text_color(t.foreground).text_size(12)
      .on_size_change((size, cx) => {
        const width = Math.round(size.width / (settings()?.zoom || 1));
        if (width !== this.width) {
          this.width = width;
          cx.notify();
        }
      })
      .child(header);
    const notes = [...this.renderEndpoints(t), ...this.renderStatus(t)];
    if (notes.length) root.child(v_flex().id("notes").w_full().flex_none().max_h(300).overflow_y_scroll().px(12).py(8).gap(6).children(notes));
    const body = h_flex().flex_1().min_h(0).w_full().items_stretch();
    if (narrow) body.child(div().flex_1().min_w(0).min_h(0).child(this.detail ? right : this.renderList(t)));
    else {
      body.child(div().w(LIST).flex_none().min_h(0).border_r(1).border_color(t.border).child(this.renderList(t)))
        .child(div().flex_1().min_w(0).min_h(0).child(right));
    }
    root.child(body);
    const modal = this.renderModal(t);
    if (modal) root.child(modal);
    return root;
  }
}
