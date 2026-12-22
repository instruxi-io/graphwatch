// The plan graph, drawn natively in graphwatch's layers look: top to bottom,
// prerequisites above, one mark and colour per state. Click a step for its
// details at the side; the wheel scrolls.
//
//   init:    this.graph = cx.new(PlanGraph, { snapshot });
//   refresh: this.graph.set_props({ snapshot });
//   render:  div().flex_1().min_h(0).child(this.graph)
//
// With `onSelect(id | null)` the parent is told which step is selected, and it
// shows that step's needs-you items itself, to answer them.
//
// `snapshot` is `graphwatch snapshot <graph> --json`, parsed; null before the
// first read. The view starts no processes and writes nothing.

import { View, div, PathBuilder, Background } from "gpui-kit";
import { v_flex, h_flex, ScrollHandle, Scrollbar } from "gpui-base";
import { theme, settings } from "herdr";
import {
  ZOOM, FOLDED_MARK, MAX_STEPS, zoomed, layout, visible, toShow, afterZoom, detail, focusRow,
  headerCounts, stateLook, needsWord, nodeName, onTheme, isLight, minZoom, NEAR, stepTo, fitZoom,
} from "./graph-layout.js";
import {
  VIEWS, viewId, LANE_COLORS, LABELS_FROM, SEGMENT_LOOK, layoutFor, seen, intoView, clock,
} from "./graph-views.js";
import { button, pill, section, stepSections } from "./cards.js";
import { along, layerCurve, lineCurve, chase, changedSteps, lineKey } from "./motion.js";

const dimmed = (node) => node.state === "waiting" || node.state === "not_run";
const titled = (node) => node.title && node.title !== nodeName(node)
  ? `${nodeName(node)}: ${node.title}` : nodeName(node);
const SIDE = 320;
// Only what is within NEAR pixels of the view is drawn: a render has 50 ms,
// whatever the size of the plan. Scrolling past half of that draws again.
const FOLLOW_MS = 80;
const LISTED = 40;
// Edges lit at once: enough to read, few enough to redraw cheaply.
const MAX_FLOWS = 12;
const CHASE_MS = 160;
const SPIN = ["◐", "◓", "◑", "◒"];
// A `loop` redraws the window at about 30 frames a second, which a big drawing
// cannot afford: past this many steps only the few-times-a-second glyphs move.
const SMALL = 40;
const STILL_LIVE = ["running"];
const CALLING = ["review", "needs_review", "decide", "held", "over_cap", "failed"];
const MAX_DOTS = 500;
const MARK_FONT = "JetBrains Mono";
const EDGE = {
  feeding: { color: "#fcba1e", light: "#b98200", width: 2 },
  settled: { color: "#28645a", light: "#8fc3b6", width: 1.5, dash: [2, 3] },
  released: { color: "#787e96", light: "#8a90a6", width: 1.5, dash: [5, 4] },
  idle: { color: "#4a4d64", light: "#c3c6d2", width: 1.5 },
};

// The snapshot, the timeline and the layout, kept off the view. Before an update the app copies
// everything reachable from a nested view's properties and gives up past 10,000
// objects, which a plan of a few hundred steps is.
const held = new WeakMap();

export class PlanGraph extends View {
  get snapshot() { return held.get(this).snapshot; }
  get laid() { return held.get(this).laid; }
  get timeline() { return held.get(this).timeline; }

  init(props, cx) {
    held.set(this, { snapshot: null, laid: null, timeline: null });
    this.mode = "layers";
    this.cursor = 0;
    this.timelineError = "";
    this.selected = null;
    this.width = 0;
    this.height = 0;
    // Null until zoomed by hand: the plan is then sized to the view.
    this.zoom = null;
    // What is entering: elements are first drawn where they start from, then
    // moved, and the move is Herdr's to animate.
    this.still = false;
    this.gen = 0;
    this.from = false;
    this.flash = null;
    this.flashes = 0;
    this.floor = ZOOM.min;
    this.scale = 1;
    this.want = null;
    this.drawn = { x: 0, y: 0 };
    this.scroll = ScrollHandle.new();
    this.side = ScrollHandle.new();
    this.keys = cx.focus_handle();
    this.tookKeys = false;
    this.take(props);
    // A scroll, by wheel or by bar, runs none of this script, so it is watched.
    cx.timer.every(FOLLOW_MS, (cx) => this.follow(cx));
  }

  update(props) {
    this.take(props);
  }

  take(props) {
    const snapshot = props?.snapshot ?? null;
    this.onSelect = props?.onSelect ?? null;
    this.onView = props?.onView ?? null;
    this.onDraw = props?.onDraw ?? null;
    this.folds = props?.folds ?? { epoch: 0, all: false, opened: [] };
    // Run, Stop and New epoch, given by the parent for the header: { note, list: [{ id, label, primary, on }] }.
    this.actions = props?.actions ?? null;
    this.info = props?.stepInfo ?? null;
    if (props?.view) this.mode = viewId(props.view);
    const had = this.timeline && this.laid?.list;
    this.timelineError = props?.timelineError ?? "";
    this.still = props?.still ?? this.still;
    const before = this.snapshot, known = this.timeline;
    const was = this.selected;
    const key = snapshot ? `${snapshot.graph?.id}@${snapshot.epoch}` : null;
    held.get(this).snapshot = snapshot;
    const other = key !== this.key;
    this.key = key;
    if (other) this.picking = false;
    // Another plan's history is not this one's.
    held.get(this).timeline = props?.timeline ?? (other ? null : this.timeline);
    // Another plan or epoch starts afresh. A refresh of the same one keeps the
    // scroll, and the selection for as long as its step is there.
    if (other || !snapshot?.nodes?.some((n) => n.id === this.selected)) this.selected = null;
    // A group just opened or folded: the step, or the group now holding it, is selected.
    if (this.next && !other) {
      const found = snapshot?.nodes?.find((n) => n.id === this.next || n.folded?.members?.includes(this.next));
      if (found && (found.id === this.next) === this.wantOpen) {
        this.selected = found.id;
        this.next = null;
        this.build();
        const box = this.laid?.at.get(found.id);
        if (box && this.width) this.goTo(this.showing(box));
        this.onSelect?.(this.selected);
      }
    }
    this.build();
    if (other) this.enter();
    else this.note(before, snapshot, known, this.timeline);
    if (other) {
      this.want = null;
      this.jump = null;
      this.opening = !!snapshot;
      this.reveal();
    }
    // A list view whose timeline has just arrived opens now.
    if (!had && this.laid?.list && !other) {
      this.enter();
      this.opening = true;
      this.reveal();
    }
    // A step the panel was asked to show is selected and gone to, once.
    const focus = props?.focus;
    const go = focus && focus.at !== this.focused && snapshot?.nodes?.some((n) => n.id === focus.id);
    if (go) {
      this.focused = focus.at;
      this.selected = focus.id;
      this.build();
      const box = this.laid?.at.get(focus.id);
      if (box && this.width && !this.opening) this.goTo(this.showing(box));
    }
    // The selected step went: folded, deleted, or another plan.
    if (was !== this.selected) this.onSelect?.(this.selected);
  }

  // Plays the drawing's arrival: on a new plan, view or folding.
  enter() {
    if (this.still) return;
    this.gen++;
    this.from = true;
    this.flash = null;
  }

  // Marks the steps and history lines a fresh reading changed.
  note(before, after, old, fresh) {
    if (this.still || !before || !after) return;
    if (before.nodes?.length !== after.nodes?.length) return this.enter();
    const steps = new Set(changedSteps(before, after));
    let lines = new Set();
    if (this.laid?.list && this.mode === "activity" && old && fresh && old !== fresh) {
      const was = new Set(layoutFor("activity", before, old, this.view(), 1).list.map(lineKey));
      lines = new Set(this.laid.list.map(lineKey).filter((k) => !was.has(k)));
    }
    if (steps.size || lines.size) this.flash = { n: ++this.flashes, steps, lines, fading: false };
  }

  // The one-off timers that turn "starts from" into "moves to".
  arm(cx) {
    if (this.from && this.arming !== this.gen) {
      this.arming = this.gen;
      cx.timer.after(50, (cx) => { this.from = false; cx.notify(); });
    }
    const flash = this.flash;
    if (flash && !flash.armed) {
      flash.armed = true;
      cx.timer.after(60, (cx) => { flash.fading = true; cx.notify(); });
      cx.timer.after(1600, (cx) => { if (this.flash === flash) { this.flash = null; cx.notify(); } });
    }
  }

  // Lays the plan out. Done here, on a change, and not in render, which has less time.
  build() {
    const count = this.snapshot?.nodes?.length ?? 0;
    const side = this.selected ? SIDE : 0;
    const room = this.width ? Math.max(0, this.width - side - 2) : 0;
    const draws = this.snapshot && count <= MAX_STEPS;
    // The zoom asked for, unless this plan in this window cannot go that far out.
    this.floor = draws && this.mode === "layers" ? minZoom(this.snapshot, this.view()) : ZOOM.min;
    const fitted = draws && this.zoom === null && this.width ? this.fit() : 1;
    this.scale = Math.max(this.zoom ?? fitted, this.floor);
    held.get(this).laid = !draws ? null
      : this.mode === "layers" ? layout(this.snapshot, room, this.scale)
        : layoutFor(this.mode, this.snapshot, this.timeline, this.view(), this.scale);
  }

  // A short plan is drawn larger while nobody has zoomed. Branch is a list, so
  // only its height counts, and it grows less.
  fit() {
    // Laid out once more to find out, so only where it could matter.
    if (this.snapshot.nodes.length > SMALL) return 1;
    if (this.mode === "layers") return fitZoom(this.snapshot, this.view());
    if (this.mode !== "branch") return 1;
    const rows = this.snapshot.nodes.length;
    return Math.max(1, Math.min(1.3, Math.floor((this.view().h / (rows * 36 + 32)) * 20) / 20));
  }

  // Where to scroll to have a box in sight. Only Layers moves the picture about:
  // a list scrolls no further than it must, and Mycelium is all in view.
  showing(box) {
    if (this.mode === "layers") return toShow(box, this.laid, this.view());
    if (this.mode === "mycelium") return { x: 0, y: 0 };
    const at = this.jump ?? this.scroll.offset();
    if (box.y === null) return { x: 0, y: at.y };
    return intoView(box.y, box.h, at, this.view(), this.laid);
  }

  setView(id, cx) {
    if (id === this.mode) return;
    this.mode = id;
    this.want = null;
    this.jump = null;
    this.build();
    this.enter();
    this.opening = true;
    this.reveal();
    this.onView?.(id);
    cx.notify();
  }

  // The size of the scroll area.
  view() {
    const side = this.selected ? SIDE : 0;
    return {
      w: Math.max(1, (this.width || 1280) - side - 2),
      h: this.scroll.viewport_size().height || Math.max(1, (this.height || 800) - 80),
    };
  }

  // Scrolls so that `at` is the corner of the view. The scroll area moves only
  // to show a child, so an unseen one the size of the view is put there and
  // asked for. It comes after the edge drawing and the layer rows.
  goTo(at) {
    this.want = at;
    this.jump = at;
    this.scroll.scroll_to_item(this.mode === "layers" ? this.laid.rows.length + 1 : 1);
  }

  // Once there is a width to lay out in: the first layer with work, and the
  // first such step in it.
  reveal() {
    if (!this.opening || !this.width || !this.laid) return;
    this.opening = false;
    // The other views open at their top, unless a step is asked for.
    if (this.mode !== "layers") {
      const chosen = this.laid.at.get(this.selected);
      this.cursor = this.laid.list ? chosen?.row ?? 0 : 0;
      this.jump = { x: 0, y: 0 };
      this.goTo(chosen && chosen.y !== null && this.mode !== "mycelium"
        ? intoView(chosen.y, chosen.h, { x: 0, y: 0 }, this.view(), this.laid) : { x: 0, y: 0 });
      return;
    }
    const row = this.laid.rows[focusRow(this.laid)] ?? [];
    const busy = row.find((box) => ["running", "ready", "decide"].includes(box.node.state));
    const box = this.laid.at.get(this.selected) ?? busy ?? row[Math.floor(row.length / 2)];
    if (box) this.goTo(this.showing(box));
  }

  follow(cx) {
    // Once drawn, the drawing takes the keyboard, so the arrows work without a click.
    if (!this.tookKeys && this.width && this.laid) {
      this.tookKeys = true;
      this.keys.focus();
    }
    this.jump = null;
    if (!this.laid || !this.partial) return;
    const at = this.scroll.offset();
    if (Math.abs(at.x - this.drawn.x) > NEAR / 2 || Math.abs(at.y - this.drawn.y) > NEAR / 2) cx.notify();
  }

  setZoom(by, cx) {
    // A plan fitted past full size is not shrunk by asking for more.
    const zoom = by > 0 ? Math.max(this.scale, zoomed(this.scale, by)) : zoomed(this.scale, by);
    if (zoom === this.scale || zoom < this.floor || !this.laid || this.mode === "mycelium" || this.laid.list) return;
    const from = this.laid, at = this.jump ?? this.scroll.offset();
    this.zoom = zoom;
    this.build();
    this.goTo(this.mode === "layers" ? afterZoom(at, this.view(), from, this.laid)
      : intoView(at.y * this.laid.size.rowH / from.size.rowH, 0, { x: 0, y: 0 }, { h: 0 }, this.laid));
    cx.notify();
  }

  // Selects a step and, if the side area would leave it out of sight, goes to it.
  select(id, cx) {
    const at = this.jump ?? this.scroll.offset();
    this.selected = id;
    this.onSelect?.(id);
    this.build();
    const box = id && this.laid?.at.get(id);
    if (box && box.y !== null) {
      const view = this.view();
      const across = this.mode !== "layers" || (box.x >= at.x && box.x + box.w <= at.x + view.w);
      if (this.mode !== "mycelium" && !(across && box.y >= at.y && box.y + box.h <= at.y + view.h)) this.goTo(this.showing(box));
    }
    cx.notify();
  }

  node_(id) {
    return this.snapshot?.nodes?.find((n) => n.id === id);
  }

  // Draws a folded group's steps.
  unfold(node) {
    const ids = node?.folded?.members;
    if (!ids?.length || !this.onDraw) return false;
    this.next = ids[0];
    this.wantOpen = true;
    this.onDraw({ open: ids });
    return true;
  }

  // Folds again the opened group a step belongs to.
  refold(id) {
    if (!this.onDraw || !this.folds.opened.some((ids) => ids.includes(id))) return false;
    this.next = id;
    this.wantOpen = false;
    this.onDraw({ fold: id });
    return true;
  }

  onKey(e, cx) {
    const m = e.modifiers;
    if (m?.control || m?.alt || m?.platform || m?.shift) return;
    if (e.key === "enter" && this.selected) {
      if (!this.unfold(this.node_(this.selected))) return;
    } else if (e.key === "x" && this.selected) {
      if (!this.refold(this.selected)) return;
    } else if (e.key === "escape" && this.selected) {
      this.select(null, cx);
    } else if (this.laid?.list) {
      if (!this.walk(e.key, cx)) return;
    } else {
      const id = stepTo(this.laid, this.selected, e.key);
      if (!id) return;
      if (id !== this.selected) this.select(id, cx);
    }
    cx.stop_propagation();
  }

  // Up and down a list's lines. A line's step is selected, and may have others.
  walk(key, cx) {
    const list = this.laid.list;
    if (!list.length || (key !== "up" && key !== "down")) return false;
    const on = this.selected && list[this.cursor]?.target?.id === this.selected;
    this.cursor = !on ? Math.min(this.cursor, list.length - 1)
      : Math.max(0, Math.min(list.length - 1, this.cursor + (key === "up" ? -1 : 1)));
    const entry = list[this.cursor];
    const at = this.jump ?? this.scroll.offset();
    if (entry.target && entry.target.id !== this.selected) this.select(entry.target.id, cx);
    const view = this.view();
    if (entry.y < at.y || entry.y + this.laid.size.rowH > at.y + view.h) {
      this.goTo(intoView(entry.y, this.laid.size.rowH, at, view, this.laid));
    }
    cx.notify();
    return true;
  }

  render(cx) {
    this.arm(cx);
    const t = theme();
    const root = v_flex().id("plan-graph").track_focus(this.keys).on_key_down((e, cx) => this.onKey(e, cx)).size_full().bg(t.surface).text_color(t.foreground).text_size(12)
      .on_size_change((size, cx) => {
        const zoom = settings()?.zoom || 1;
        const width = Math.round(size.width / zoom), height = Math.round(size.height / zoom);
        if (width !== this.width || height !== this.height) {
          this.width = width;
          this.height = height;
          this.build();
          this.reveal();
          cx.notify();
        }
      });
    if (!this.snapshot) return root.p(12).child(div().text_color(t.muted).child("No plan to draw yet."));
    const light = isLight(t.surface);
    const plan = this.laid;
    if (!plan && this.snapshot.nodes.length <= MAX_STEPS) {
      return root.child(this.header(t, light)).child(div().p(12).text_color(t.muted)
        .child(this.timelineError ? `The plan's timeline could not be read: ${this.timelineError}` : "Reading the plan's timeline…"));
    }
    if (!plan) {
      return root.child(this.header(t, light)).child(v_flex().p(12).gap(6)
        .child(div().child(`${this.snapshot.nodes.length} steps are too many to draw here (the limit is ${MAX_STEPS}).`))
        .child(div().text_color(t.muted).child("Watch this plan in the terminal:"))
        .child(div().font_family(MARK_FONT).child(`graphwatch --graph ${this.snapshot.graph?.id}`)));
    }
    const chosen = this.selected ? detail(this.snapshot, plan, this.selected) : null;
    const body = h_flex().flex_1().min_h(0).w_full().items_stretch()
      // Never faded in: a window in the background may not advance the fade, leaving it blank.
      .child(h_flex().id("stage").flex_1().min_w(0).min_h(0).items_stretch()
        .child(this.mode === "layers" ? this.canvas(plan, t, light) : this.other(plan, t, light)));
    return root
      .child(this.header(t, light))
      .child(chosen ? body.child(this.detailArea(chosen, t, light)) : body);
  }

  header(t, light) {
    const s = this.snapshot;
    const waiting = s.needs_you?.length ?? 0;
    const counts = headerCounts(s).filter((c) => c.count > 0).map((c) =>
      h_flex().flex_none().gap(4).items_center()
        .child(div().font_family(MARK_FONT).text_color(onTheme(c.color, light)).child(c.mark))
        .child(div().text_color(t.muted).child(`${c.count} ${c.label}`)));
    const small = (id, label, on, active) => div().id(id).h(24).px(9).flex().items_center().flex_none().rounded(6).border(1).cursor_pointer()
      .border_color(active ? t.accent : t.border).text_color(t.foreground)
      .hover((s) => s.bg(t.hover)).on_click((_e, cx) => { on(cx); cx.notify(); }).child(label);
    // Row one: which plan, then what can be done with it.
    const title = h_flex().w_full().flex_wrap().gap(8).items_center()
      .child(div().flex_1().min_w(180).truncate().text_size(15).font_semibold().child(s.graph?.title || s.graph?.id || "plan"));
    const epochs = s.epochs ?? [];
    if (epochs.length > 1 && this.onDraw) {
      title.child(small("epoch", `epoch ${s.epoch} ${this.picking ? "▴" : "▾"}`, () => { this.picking = !this.picking; }, s.history));
    } else if (s.epoch) title.child(div().flex_none().text_color(t.dim).child(`epoch ${s.epoch}`));
    if (s.history && this.onDraw) title.child(small("epoch-current", "Go to current", () => this.onDraw({ epoch: 0 }), true));
    if (this.actions?.note) title.child(div().flex_none().text_color(t.ansi3).font_semibold().child(this.actions.note));
    for (const a of this.actions?.list ?? []) title.child(button(a.id, a.label, t, a.on, { primary: a.primary }));
    // Row two: how it is drawn, and what is in it.
    const views = h_flex().max_w_full().flex_wrap().rounded(8).border(1).border_color(t.border).overflow_hidden()
      .children(VIEWS.map((v) => div().id(`view-${v.id}`).h(24).px(10).flex().items_center().cursor_pointer()
        .text_color(v.id === this.mode ? t.foreground : t.muted)
        .when(v.id === this.mode, (el) => el.bg(t.selected).font_semibold())
        .hover((s) => s.bg(t.hover))
        .on_click((_e, cx) => this.setView(v.id, cx))
        .child(v.label)));
    const right = h_flex().flex_none().gap(8).items_center();
    const groups = s.nodes?.some((n) => n.folded) || this.folds.all || this.folds.opened.length;
    if (groups && this.onDraw) {
      right.child(small("show-all", this.folds.all ? "Fold finished" : "Show all steps",
        () => this.onDraw({ all: !this.folds.all }), this.folds.all));
    }
    const step = (id, label, by) => div().id(id).h(24).px(9).flex().items_center().rounded(6).border(1).border_color(t.border).cursor_pointer()
      .text_color((by > 0 && this.scale >= ZOOM.max) || zoomed(this.scale, by) === this.scale || zoomed(this.scale, by) < this.floor ? t.dim : t.foreground)
      .hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.setZoom(by, cx)).child(label);
    if (this.mode === "layers" || this.mode === "branch") right.child(h_flex().gap(4).items_center()
      .child(step("zoom-out", "−", -ZOOM.step))
      .child(div().w(38).flex().justify_center().text_color(t.dim).child(`${Math.round(this.scale * 100)}%`))
      .child(step("zoom-in", "+", ZOOM.step)));
    const tally = h_flex().flex_1().min_w(200).flex_wrap().gap(12).justify_end().children(counts);
    if (waiting) tally.child(div().flex_none().font_semibold().text_color(onTheme("#fabe3c", light)).child(`needs you: ${waiting}`));
    const head = v_flex().w_full().px(12).py(10).gap(8).border_b(1).border_color(t.border).child(title);
    if (this.picking) {
      head.child(v_flex().id("epoch-list").w_full().max_h(150).overflow_y_scroll().gap(1)
        .children(epochs.map((e) => h_flex().id(`epoch-${e.epoch}`).w_full().flex_none().gap(10).px(8).py(2).rounded(4)
          .cursor_pointer().hover((h) => h.bg(t.hover))
          .when(e.epoch === s.epoch, (el) => el.bg(t.selected))
          .on_click((_e, cx) => {
            this.picking = false;
            this.onDraw({ epoch: e.current ? 0 : e.epoch });
            cx.notify();
          })
          .child(div().w(90).flex_shrink_0().child(e.current ? `${e.epoch} · current` : `${e.epoch}`))
          .child(div().w(150).flex_shrink_0().text_color(t.dim).child(String(e.started_at ?? "").slice(0, 16).replace("T", " ")))
          .child(div().w(150).flex_shrink_0().text_color(t.muted)
            .child(e.stats ? `${e.stats.done}/${e.stats.nodes} done, ${e.stats.failed} failed` : ""))
          .child(div().min_w(0).truncate().text_color(t.dim).child(e.start_reason ?? "")))));
    }
    head.child(h_flex().w_full().flex_wrap().gap(12).items_center().child(views).child(tally).child(right));
    if (s.history) {
      head.child(div().w_full().text_color(onTheme("#fabe3c", light)).child(
        `Past epoch ${s.epoch}, read-only. Steps are the plan's current ones, each as its last run of that epoch left it; nothing here can be answered.`));
    }
    return head;
  }

  canvas(plan, t, light) {
    const at = this.jump ?? this.scroll.offset();
    const view = this.view();
    const near = visible(plan, { x: at.x - NEAR, y: at.y - NEAR, w: view.w + 2 * NEAR, h: view.h + 2 * NEAR });
    this.drawn = { x: at.x, y: at.y };
    this.partial = plan.width > view.w || plan.height > view.h;
    // Every layer is a child, empty or not, so reveal can count on their number.
    const rows = near.rows.map((row) =>
      div().relative().flex_shrink_0().w(plan.width).h(plan.size.rowH)
        .children(row.flatMap((box) => this.node(box, plan.size, t, light))));
    // The scroll area takes its size from the box around it, never its content.
    const area = v_flex().id("graph-scroll").size_full().relative().items_start()
      .overflow_scroll().track_scroll(this.scroll)
      .child(this.edges(plan, near.edges, t, light))
      .children(rows)
      .child(this.around(plan, view));
    return div().flex_1().min_w(0).min_h(0).relative().overflow_hidden()
      .child(area)
      .child(Scrollbar.new("graph-scroll").absolute().inset_0());
  }

  // The views besides Layers: one box the size of the plan holding what is in
  // sight, then the marker goTo() asks for. Mycelium is the size of the view and
  // does not scroll.
  other(plan, t, light) {
    const fixed = this.mode === "mycelium";
    const at = fixed ? { x: 0, y: 0 } : this.jump ?? this.scroll.offset();
    const view = this.view();
    const near = seen(plan, { y: at.y - NEAR, h: view.h + 2 * NEAR });
    this.drawn = { x: at.x, y: at.y };
    this.partial = !fixed && plan.height > view.h;
    const content = div().relative().flex_shrink_0().w(plan.width).h(plan.height);
    if (this.mode === "branch") this.branch(content, plan, near, t, light);
    else if (this.mode === "mycelium") this.mycelium(content, plan, near, t, light);
    else if (this.mode === "waterfall") this.waterfall(content, plan, near, t, light);
    else this.activity(content, plan, near, t, light);
    const area = v_flex().id("graph-scroll").size_full().relative().items_start()
      .track_scroll(this.scroll);
    if (fixed) area.overflow_hidden(); else area.overflow_scroll();
    area.child(content).child(this.around(plan, view));
    const box = div().flex_1().min_w(0).min_h(0).relative().overflow_hidden().child(area);
    return fixed ? box : box.child(Scrollbar.new("graph-scroll").absolute().inset_0());
  }

  // One path for the lines of a colour. A segment is straight, a curve between
  // two heights, or a curve with its two controls.
  stroke(plan, list, color, width, dash) {
    let path = PathBuilder.stroke(width);
    if (dash) path = path.dash_array(dash);
    for (const line of list) {
      for (const [x0, y0, x1, y1, ax, ay, bx, by] of line.segs) {
        path = path.move_to(x0, y0);
        if (ax !== undefined) path = path.cubic_bezier_to(x1, y1, ax, ay, bx, by);
        else if (x0 === x1) path = path.line_to(x1, y1);
        else path = path.cubic_bezier_to(x1, y1, x0, (y0 + y1) / 2, x1, (y0 + y1) / 2);
      }
    }
    return window.paint_path(path.build(), Background.solid(color))
      .absolute().top(0).left(0).w(plan.width).h(plan.height);
  }

  // Light running along the edges into running steps.
  flows(edges, plan, color) {
    const layer = div().absolute().top(0).left(0).w(1).h(1);
    if (this.still) return layer;
    for (const { segs, curve } of edges.slice(0, MAX_FLOWS)) {
      along(segs, curve).forEach(([x, y], i) => {
        layer.child(div().absolute().left(x - 7).top(y - 7).w(14).h(14).flex().items_center().justify_center()
          .font_family(MARK_FONT).text_size(9).text_color(color).frames(chase(i), CHASE_MS));
      });
    }
    return layer;
  }

  // A soft patch of a step's colour behind it, breathing while it runs.
  halo(id, state, x, y, w, h, color, round) {
    const live = STILL_LIVE.includes(state);
    if (!live && !CALLING.includes(state)) return [];
    const glow = (spread, rest, low, high) => {
      const el = div().id(`halo-${spread}-${id}`).absolute().left(x - spread).top(y - spread)
        .w(w + 2 * spread).h(h + 2 * spread).rounded(round + spread).bg(color).opacity(rest);
      if (live && this.breathes()) el.loop("opacity", { from: low, to: high, period: 1800 });
      return el;
    };
    return [glow(9, 0.07, 0.02, 0.13), glow(4, 0.12, 0.05, 0.24)];
  }

  // A ring that fades from a step whose state has just changed.
  changed(id, x, y, w, h, color, round) {
    const flash = this.flash;
    if (!flash?.steps.has(id)) return [];
    return [div().id(`flash-${flash.n}-${id}`).absolute().left(x).top(y).w(w).h(h).rounded(round).border(2).border_color(color)
      .opacity(flash.fading ? 0 : 1).transition("opacity", { duration: 1300, easing: "ease-out" })];
  }

  breathes() {
    return !this.still && (this.snapshot?.nodes?.length ?? 0) <= SMALL;
  }

  // The mark of a running step turns.
  spin(mark) {
    if (!this.still) mark.frames(SPIN, 240);
    return mark;
  }

  mark(node, size, color) {
    const mark = div().font_family(MARK_FONT).text_size(size).text_color(color)
      .child(node.folded ? FOLDED_MARK : stateLook(node.state).mark);
    return node.state === "running" && !node.folded ? this.spin(mark) : mark;
  }

  branch(content, plan, near, t, light) {
    const z = this.scale;
    for (let c = 0; c < LANE_COLORS.length; c++) {
      const list = near.lines.filter((l) => l.color === c);
      if (list.length) content.child(this.stroke(plan, list, onTheme(LANE_COLORS[c], light), 2));
    }
    const running = near.lines.filter((l) => l.to && plan.at.get(l.to)?.node.state === "running");
    for (const box of near.rows) {
      const { node } = box;
      const look = stateLook(node.folded ? "done" : node.state);
      const selected = node.id === this.selected;
      const color = onTheme(look.color, light);
      const row = div().id(`step-${node.id}`).absolute().left(0).top(box.y).w(plan.width).h(box.h)
        .cursor_pointer().text_size(Math.max(8, 12 * z))
        .hover((s) => s.bg(t.hover))
        .on_click((_e, cx) => this.select(selected ? null : node.id, cx))
        .tooltip(`${titled(node)} — ${node.folded ? "done, folded" : look.label}`);
      if (selected) row.bg(t.selected);
      const r = Math.round(9 * z), mid = box.h / 2;
      const state = node.folded ? "done" : node.state;
      row.children(this.halo(node.id, state, box.dot - r, mid - r, 2 * r, 2 * r, color, r))
        .children(this.changed(node.id, 0, 1, plan.width, box.h - 2, color, 6))
        .child(div().absolute().left(box.dot - r).top(mid - r).w(2 * r).h(2 * r).rounded(r).bg(t.surface)
          .border(1).border_color(dimmed(node) ? t.border : color).flex().items_center().justify_center()
          .child(this.mark(node, Math.max(8, 11 * z), color)));
      const words = h_flex().absolute().left(box.text).top(0).h(box.h).w(Math.max(1, plan.width - box.text - 10))
        .gap(8).items_center()
        .child(div().min_w(0).truncate().font_semibold().text_color(dimmed(node) ? t.muted : t.foreground).child(nodeName(node)))
        .child(div().min_w(0).flex_1().truncate().text_color(t.dim).child(node.title && node.title !== nodeName(node) ? node.title : ""))
        .child(div().flex_shrink_0().px(8).rounded(9).border(1).border_color(dimmed(node) ? t.border : color)
          .text_size(Math.max(8, 10.5 * z)).text_color(color).child(node.folded ? "done, folded" : look.label));
      if (box.hidden) words.child(div().flex_shrink_0().text_color(t.dim).child(`+${box.hidden} not drawn`));
      content.child(row.child(words));
    }
    content.child(this.flows(running.map((l) => ({ segs: l.segs, curve: lineCurve })), plan, onTheme(EDGE.feeding.color, light)));
  }

  // Past MAX_DOTS the steps are painted rather than built, one path a colour: the
  // arrows still move among them, and the chosen one is drawn over the rest.
  mycelium(content, plan, near, t, light) {
    const dot = plan.size.dot, k = plan.scale;
    if (plan.rings.length) content.child(this.stroke(plan, plan.rings, t.border, 1));
    for (const [kind, look] of Object.entries(EDGE)) {
      const list = near.lines.filter((l) => l.kind === kind);
      if (list.length) content.child(this.stroke(plan, list, light ? look.light : look.color, look.width, look.dash));
    }
    content.child(this.flows(near.lines.filter((l) => l.kind === "feeding").map((l) => ({ segs: l.segs, curve: lineCurve })),
      plan, onTheme(EDGE.feeding.color, light)));
    const mine = near.lines.filter((l) => l.from === this.selected || l.to === this.selected);
    if (mine.length) content.child(this.stroke(plan, mine, t.accent, 2.5));
    let boxes = near.rows;
    if (boxes.length > MAX_DOTS) {
      const colors = new Map();
      for (const box of boxes) {
        const color = onTheme(stateLook(box.node.folded ? "done" : box.node.state).color, light);
        (colors.get(color) ?? colors.set(color, []).get(color)).push({ segs: [[box.px - 2, box.py, box.px + 2, box.py]] });
      }
      for (const [color, list] of colors) content.child(this.stroke(plan, list, color, 4));
      boxes = boxes.filter((b) => b.node.id === this.selected);
    }
    for (const box of boxes) {
      const { node } = box;
      const look = stateLook(node.folded ? "done" : node.state);
      const color = onTheme(look.color, light);
      const selected = node.id === this.selected;
      const quiet = dimmed(node) || node.state === "done";
      const ring = h_flex().w(dot).h(dot).rounded(dot / 2).items_center().justify_center()
        .border(selected ? 2 : 1).border_color(selected ? t.accent : quiet ? t.border : color)
        .bg(selected ? t.selected : t.raised);
      // A dot too small for a mark is filled with its colour instead.
      if (dot < 12) ring.bg(color);
      else ring.child(this.mark(node, Math.max(8, 13 * k), color));
      const step = v_flex().id(`step-${node.id}`).absolute().left(box.x).top(box.y).w(box.w)
        .items_center().gap(2).cursor_pointer()
        .tooltip(`${titled(node)} — ${node.folded ? "done, folded" : look.label}`)
        .on_click((_e, cx) => this.select(selected ? null : node.id, cx))
        .child(ring);
      const gx = Math.round(box.px - dot / 2), gy = box.y;
      content.children(this.halo(node.id, node.folded ? "done" : node.state, gx, gy, dot, dot, color, dot / 2))
        .children(this.changed(node.id, gx - 4, gy - 4, dot + 8, dot + 8, color, dot / 2 + 4));
      if (k >= LABELS_FROM) {
        step.child(div().max_w(box.w).truncate().text_size(Math.max(8, 11 * k))
          .text_color(dimmed(node) ? t.muted : t.foreground).child(nodeName(node)));
      }
      // Grown from the middle out, a layer at a time.
      if (near.rows.length <= MAX_DOTS) {
        step.id(`step-${node.id}`).opacity(this.from ? 0 : 1)
          .transition("opacity", { duration: 320, delay: Math.min(900, box.row * 110), easing: "ease-out" });
      }
      content.child(step);
    }
  }

  // A line of a list view, which selects its step.
  line(entry, plan, id, t) {
    const target = entry.target?.id;
    const row = div().id(id).absolute().left(0).top(entry.y).w(plan.width).h(plan.size.rowH)
      .hover((s) => s.bg(t.hover));
    if (target) {
      row.cursor_pointer().on_click((_e, cx) => {
        this.cursor = entry.index;
        this.select(target === this.selected ? null : target, cx);
      });
      if (target === this.selected) row.bg(t.selected);
    }
    return row;
  }

  waterfall(content, plan, near, t, light) {
    const { label, bar } = plan.cols;
    const left = label + 8;
    const legend = h_flex().absolute().left(8).top(6).gap(12).items_center()
      .children(Object.values(SEGMENT_LOOK).map((l) => h_flex().gap(4).items_center()
        .child(div().w(9).h(9).rounded(2).bg(onTheme(l.color, light)))
        .child(div().text_color(t.muted).child(l.label))));
    if (plan.gaps.length) legend.child(div().text_color(t.dim).child("| idle time folded"));
    content.child(legend);
    for (let q = 0; q <= 4; q++) {
      content.child(div().absolute().left(left + (bar * q) / 4).top(plan.size.pad).w(1)
        .h(plan.height - plan.size.pad).bg(t.border).opacity(0.45));
    }
    for (const gap of plan.gaps) {
      content.child(div().absolute().left(left + gap.x + gap.w / 2).top(plan.size.pad).w(1)
        .h(plan.height - plan.size.pad).bg(t.border));
    }
    for (const entry of near.rows) {
      const node = entry.target;
      const look = stateLook(entry.state);
      const row = this.line(entry, plan, `bar-${entry.id}`, t);
      const h = plan.size.rowH;
      if (entry.index % 2) row.child(div().absolute().left(4).top(1).w(plan.width - 8).h(h - 2).rounded(6).bg(t.raised).opacity(0.45));
      if (node) row.children(this.changed(node.id, 4, 1, plan.width - 8, h - 2, onTheme(look.color, light), 6));
      row.child(h_flex().absolute().left(8).top(0).w(label - 8).h(plan.size.rowH).gap(6).items_center()
        .child(div().font_family(MARK_FONT).text_color(onTheme(look.color, light)).child(node?.folded ? FOLDED_MARK : look.mark))
        .child(div().min_w(0).truncate().text_color(entry.critical ? t.foreground : t.muted)
          .child(entry.critical ? `${entry.key} ★` : entry.key)));
      entry.bars.forEach((b, i) => {
        const thick = b.kind === "queued" ? 6 : 16;
        const wide = Math.max(4, Math.min(b.w, bar - b.x));
        const el = div().id(`bar-${this.gen}-${entry.id}-${i}`).absolute().left(left + b.x).top((h - thick) / 2)
          .w(this.from ? 0 : wide).h(thick).rounded(thick / 2).bg(onTheme(SEGMENT_LOOK[b.kind].color, light))
          .transition("width", { duration: 520, delay: Math.min(420, entry.index * 30), easing: "ease-out" });
        if (b.live && this.breathes() && !this.from) el.loop("opacity", { from: 0.55, to: 1, period: 1600 });
        row.child(el);
      });
      row.child(h_flex().absolute().left(left + bar + 8).top(0).h(h).items_center().text_color(t.dim).child(entry.time));
      content.child(row);
    }
  }

  activity(content, plan, near, t, light) {
    if (!plan.list.length) content.child(div().absolute().left(12).top(10).text_color(t.muted).child("Nothing has run in this plan yet."));
    // The thread the history hangs on.
    if (plan.list.length > 1) {
      content.child(div().absolute().left(157).top(plan.size.pad + plan.size.rowH / 2).w(2)
        .h((plan.list.length - 1) * plan.size.rowH).bg(t.border));
    }
    for (const entry of near.rows) {
      const key = lineKey(entry);
      const row = this.line(entry, plan, `log-${key}`, t);
      const older = plan.older && entry.index === plan.list.length - 1;
      const color = onTheme(SEGMENT_LOOK[entry.kind].color, light);
      const fresh = this.flash?.lines.has(key);
      // New lines, and the first screenful of a view just opened, slide in.
      const coming = fresh ? !this.flash.fading : this.from && entry.index < 30;
      const wait = fresh ? 0 : Math.min(360, entry.index * 24);
      const body = h_flex().id(`line-${this.gen}-${key}`).absolute().top(0).left(coming ? -18 : 0).w(plan.width).h(plan.size.rowH)
        .px(12).gap(12).items_center().opacity(coming ? 0 : 1)
        .transition("left", { duration: 280, delay: wait, easing: "ease-out" })
        .transition("opacity", { duration: 280, delay: wait })
        .child(div().flex_shrink_0().w(128).font_family(MARK_FONT).text_color(t.dim).child(clock(entry.when)))
        .child(div().flex_shrink_0().w(12).h(12).rounded(6).bg(color).border(2).border_color(t.surface))
        .child(div().flex_shrink_0().w(180).truncate().font_semibold().child(entry.key))
        .child(div().min_w(0).truncate().text_color(t.muted)
          .child(older ? `${entry.what} (${plan.older} older lines not shown)` : entry.what));
      content.child(row.child(body));
    }
  }

  // The unseen child goTo() asks for.
  around(plan, view) {
    const marker = div().absolute();
    const at = this.want;
    if (!at) return marker.top(0).left(0).w(1).h(1);
    return marker.top(at.y).left(at.x)
      .w(Math.max(1, Math.min(view.w, plan.width - at.x))).h(Math.max(1, Math.min(view.h, plan.height - at.y)));
  }

  // One path for each kind of edge, under the steps. The selected step's edges
  // are drawn again on top in the accent colour.
  edges(plan, near, t, light) {
    const paint = (list, color, width, dash) => {
      let path = PathBuilder.stroke(width);
      if (dash) path = path.dash_array(dash);
      for (const e of list) {
        path = path.move_to(e.x1, e.y1);
        for (const [x0, y0, x1, y1, bend = (y0 + y1) / 2] of e.segs) {
          path = x0 === x1 && y0 !== y1 ? path.line_to(x1, y1) : path.cubic_bezier_to(x1, y1, x0, bend, x1, bend);
        }
      }
      return window.paint_path(path.build(), Background.solid(color))
        .absolute().top(0).left(0).w(plan.width).h(plan.height);
    };
    const layer = div().absolute().top(0).left(0).w(plan.width).h(plan.height);
    for (const [kind, look] of Object.entries(EDGE)) {
      const list = near.filter((e) => e.kind === kind);
      if (list.length) layer.child(paint(list, light ? look.light : look.color, look.width, look.dash));
    }
    const mine = near.filter((e) => e.from === this.selected || e.to === this.selected);
    if (mine.length) layer.child(paint(mine, t.accent, 2.5));
    layer.child(this.flows(near.filter((e) => e.kind === "feeding").map((e) => ({ segs: e.segs, curve: layerCurve })),
      plan, onTheme(EDGE.feeding.color, light)));
    return layer;
  }

  // A step's card, after whatever glows behind it: its key and state over its title.
  node(box, size, t, light) {
    const z = this.scale;
    const { node } = box;
    const state = node.folded ? "done" : node.state;
    const look = stateLook(state);
    const color = onTheme(look.color, light);
    const selected = node.id === this.selected;
    const quiet = dimmed(node) || state === "done" || state === "cancelled";
    const round = Math.round(12 * z);
    const titleText = node.title && node.title !== nodeName(node) ? node.title : "";
    const el = v_flex().id(`step-${node.id}`)
      .absolute().left(box.x).top(size.pad).w(box.w).h(box.h).justify_center().gap(3 * z)
      .pl(14 * z).pr(10 * z).rounded(round).border(selected ? 2 : 1).overflow_hidden()
      .border_color(selected ? t.accent : quiet ? t.border : color)
      .bg(selected ? t.selected : t.raised).cursor_pointer()
      .hover((s) => s.bg(t.hover))
      .tooltip(`${titled(node)} — ${node.folded ? "done, folded" : look.label}`)
      // A folded group opens on a click; its details are one arrow key away.
      .on_click((_e, cx) => (node.folded && this.unfold(node) ? cx.notify() : this.select(selected ? null : node.id, cx)))
      // The state's colour down the side, so a plan reads at a glance.
      // A card-sized left border, not a bar: a bar's square ends stick out of the rounded corners.
      .child(div().absolute().left(-(selected ? 2 : 1)).top(-(selected ? 2 : 1)).w(box.w).h(box.h).rounded(round)
        .border_l(Math.max(3, Math.round(4 * z))).border_color(color).opacity(dimmed(node) ? 0.35 : 1));
    const top = h_flex().w_full().gap(6 * z).items_center().text_size(Math.max(8, 12.5 * z))
      .child(this.mark(node, Math.max(9, 13 * z), color))
      .child(div().flex_1().min_w(0).truncate().font_semibold().text_color(dimmed(node) ? t.muted : t.foreground)
        .child(nodeName(node)));
    if (!quiet || needsWord(node.state)) top.child(div().flex_shrink_0().text_size(Math.max(8, 10.5 * z)).text_color(color).child(look.label));
    el.child(top);
    if (titleText) el.child(div().w_full().truncate().text_size(Math.max(8, 11 * z)).text_color(dimmed(node) ? t.dim : t.muted).child(titleText));
    if (node.kind === "gate") el.border_dashed();
    return [
      ...this.halo(node.id, state, box.x, size.pad, box.w, box.h, color, round),
      el,
      ...this.changed(node.id, box.x - 3, size.pad - 3, box.w + 6, box.h + 6, color, round + 3),
    ];
  }

  detailArea(d, t, light) {
    const { node } = d;
    const look = stateLook(node.folded ? "done" : node.state);
    const link = (side) => (other) => {
      const l = stateLook(other.folded ? "done" : other.state);
      return h_flex().id(`${side}-${other.id}`).w_full().gap(8).items_center().px(4).py(3).rounded(6).cursor_pointer()
        .hover((s) => s.bg(t.hover))
        .on_click((_e, cx) => this.select(other.id, cx))
        .child(div().font_family(MARK_FONT).flex_none().text_color(onTheme(l.color, light)).child(other.folded ? FOLDED_MARK : l.mark))
        .child(div().flex_1().min_w(0).truncate().child(nodeName(other)));
    };
    // A step with hundreds of neighbours lists the first of them.
    const some = (list, side) => [
      ...list.slice(0, LISTED).map(link(side)),
      ...(list.length > LISTED ? [div().px(4).text_color(t.muted).child(`and ${list.length - LISTED} more`)] : []),
    ];
    const items = d.items.map((i) => {
      const box = v_flex().w_full().flex_none().gap(4).p(14).rounded(16).border(1).border_color(onTheme("#fabe3c", light)).bg(t.raised)
        .child(div().font_semibold().child([i.type, i.item_kind, i.held_why].filter(Boolean).join(" · ")));
      for (const line of [i.title !== node.title && i.title, i.detail !== i.title && i.detail, i.cap]) {
        if (line) box.child(div().w_full().text_color(t.muted).child(line));
      }
      const choices = i.options ?? i.actions;
      if (choices?.length) box.child(div().text_color(t.muted).child(`answers: ${choices.join(", ")}`));
      return box;
    });
    const list = v_flex().id("detail-scroll").size_full().min_h(0).p(14).gap(12)
      .overflow_y_scrollbar().track_scroll(this.side)
      .child(h_flex().w_full().flex_none().gap(8).items_center()
        .child(pill(node.folded ? "done, folded" : look.label, onTheme(look.color, light)))
        .child(div().flex_1())
        .child(div().id("detail-close").px(8).py(2).rounded(6).cursor_pointer().text_color(t.muted)
          .hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.select(null, cx)).child("✕")))
      .child(v_flex().w_full().flex_none().gap(3)
        .child(div().w_full().text_size(18).font_semibold().child(node.title || nodeName(node)))
        .child(div().text_color(t.dim).child([!node.folded && node.key, `layer ${node.layer}`, node.kind ?? "task"].filter(Boolean).join(" · "))));
    if (items.length && this.onSelect) list.child(div().w_full().flex_none().text_color(onTheme("#fabe3c", light)).child("Answered below the drawing."));
    else if (items.length) list.children(items);
    // The parent reads the step's own details; a drawing with no parent has none.
    if (this.onSelect && !node.folded) list.children(stepSections(t, this.info?.id === node.id ? this.info : null));
    if (d.needs.length) list.child(section(t, "Needs", some(d.needs, "needs"), d.needs.length));
    if (d.unblocks.length) list.child(section(t, "Unblocks", some(d.unblocks, "unblocks"), d.unblocks.length));
    // The snapshot gives a folded step's id and nothing to name it by.
    if (node.folded) {
      list.child(div().w_full().text_color(t.muted)
        .child(`${node.folded.count} finished steps, drawn as one.`));
      list.child(button("unfold", "Open these steps (Enter)", t, (cx) => { this.unfold(node); cx.notify(); }));
    } else if (this.folds.opened.some((ids) => ids.includes(node.id))) {
      list.child(button("refold", "Fold these steps again (x)", t, (cx) => { this.refold(node.id); cx.notify(); }));
    }
    return div().w(SIDE).flex_shrink_0().min_h(0).border_l(1).border_color(t.border).bg(t.chrome)
      .child(list);
  }
}
