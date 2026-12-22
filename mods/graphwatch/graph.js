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
  headerCounts, stateLook, needsWord, nodeName, onTheme, isLight, minZoom, NEAR, stepTo,
} from "./graph-layout.js";

const titled = (node) => node.title && node.title !== nodeName(node)
  ? `${nodeName(node)}: ${node.title}` : nodeName(node);
const SIDE = 280;
// Only what is within NEAR pixels of the view is drawn: a render has 50 ms,
// whatever the size of the plan. Scrolling past half of that draws again.
const FOLLOW_MS = 80;
const LISTED = 40;
const MARK_FONT = "JetBrains Mono";
const EDGE = {
  feeding: { color: "#fcba1e", light: "#b98200", width: 2 },
  settled: { color: "#28645a", light: "#8fc3b6", width: 1.5, dash: [2, 3] },
  released: { color: "#787e96", light: "#8a90a6", width: 1.5, dash: [5, 4] },
  idle: { color: "#4a4d64", light: "#c3c6d2", width: 1.5 },
};

// The snapshot and its layout, kept off the view. Before an update the app copies
// everything reachable from a nested view's properties and gives up past 10,000
// objects, which a plan of a few hundred steps is.
const held = new WeakMap();

export class PlanGraph extends View {
  get snapshot() { return held.get(this).snapshot; }
  get laid() { return held.get(this).laid; }

  init(props, cx) {
    held.set(this, { snapshot: null, laid: null });
    this.selected = null;
    this.width = 0;
    this.height = 0;
    this.zoom = 1;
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
    const was = this.selected;
    const key = snapshot ? `${snapshot.graph?.id}@${snapshot.epoch}` : null;
    held.get(this).snapshot = snapshot;
    const other = key !== this.key;
    this.key = key;
    // Another plan or epoch starts afresh. A refresh of the same one keeps the
    // scroll, and the selection for as long as its step is there.
    if (other || !snapshot?.nodes?.some((n) => n.id === this.selected)) this.selected = null;
    this.build();
    if (other) {
      this.want = null;
      this.jump = null;
      this.opening = !!snapshot;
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
      if (box && this.width && !this.opening) this.goTo(toShow(box, this.laid, this.view()));
    }
    // The selected step went: folded, deleted, or another plan.
    if (was !== this.selected) this.onSelect?.(this.selected);
  }

  // Lays the plan out. Done here, on a change, and not in render, which has less time.
  build() {
    const count = this.snapshot?.nodes?.length ?? 0;
    const side = this.selected ? SIDE : 0;
    const room = this.width ? Math.max(0, this.width - side - 2) : 0;
    const draws = this.snapshot && count <= MAX_STEPS;
    // The zoom asked for, unless this plan in this window cannot go that far out.
    this.floor = draws ? minZoom(this.snapshot, this.view()) : ZOOM.min;
    this.scale = Math.max(this.zoom, this.floor);
    held.get(this).laid = draws ? layout(this.snapshot, room, this.scale) : null;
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
    this.scroll.scroll_to_item(this.laid.rows.length + 1);
  }

  // Once there is a width to lay out in: the first layer with work, and the
  // first such step in it.
  reveal() {
    if (!this.opening || !this.width || !this.laid) return;
    this.opening = false;
    const row = this.laid.rows[focusRow(this.laid)] ?? [];
    const busy = row.find((box) => ["running", "ready", "decide"].includes(box.node.state));
    const box = this.laid.at.get(this.selected) ?? busy ?? row[Math.floor(row.length / 2)];
    if (box) this.goTo(toShow(box, this.laid, this.view()));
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
    const zoom = zoomed(this.scale, by);
    if (zoom === this.scale || zoom < this.floor || !this.laid) return;
    const from = this.laid, at = this.jump ?? this.scroll.offset();
    this.zoom = zoom;
    this.build();
    this.goTo(afterZoom(at, this.view(), from, this.laid));
    cx.notify();
  }

  // Selects a step and, if the side area would leave it out of sight, goes to it.
  select(id, cx) {
    const at = this.jump ?? this.scroll.offset();
    this.selected = id;
    this.onSelect?.(id);
    this.build();
    const box = id && this.laid?.at.get(id);
    if (box) {
      const view = this.view();
      const seen = box.x >= at.x && box.x + box.w <= at.x + view.w && box.y >= at.y && box.y + box.h <= at.y + view.h;
      if (!seen) this.goTo(toShow(box, this.laid, view));
    }
    cx.notify();
  }

  onKey(e, cx) {
    const m = e.modifiers;
    if (m?.control || m?.alt || m?.platform || m?.shift) return;
    if (e.key === "escape" && this.selected) {
      this.select(null, cx);
    } else {
      const id = stepTo(this.laid, this.selected, e.key);
      if (!id) return;
      if (id !== this.selected) this.select(id, cx);
    }
    cx.stop_propagation();
  }

  render(_cx) {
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
    if (!plan) {
      return root.child(this.header(t, light)).child(v_flex().p(12).gap(6)
        .child(div().child(`${this.snapshot.nodes.length} steps are too many to draw here (the limit is ${MAX_STEPS}).`))
        .child(div().text_color(t.muted).child("Watch this plan in the terminal:"))
        .child(div().font_family(MARK_FONT).child(`graphwatch --graph ${this.snapshot.graph?.id}`)));
    }
    const chosen = this.selected ? detail(this.snapshot, plan, this.selected) : null;
    const body = h_flex().flex_1().min_h(0).w_full().items_stretch()
      .child(this.canvas(plan, t, light));
    return root
      .child(this.header(t, light))
      .child(chosen ? body.child(this.detailArea(chosen, t, light)) : body);
  }

  header(t, light) {
    const s = this.snapshot;
    const waiting = s.needs_you?.length ?? 0;
    const counts = headerCounts(s).map((c) =>
      h_flex().gap(4).items_center()
        .child(div().font_family(MARK_FONT).text_color(onTheme(c.color, light)).child(c.mark))
        .child(div().text_color(t.muted).child(`${c.count} ${c.label}`)));
    const title = h_flex().gap(10).items_center().w_full()
      .child(div().flex_1().min_w(0).truncate().text_size(14).font_semibold().child(s.graph?.title || s.graph?.id || "plan"));
    if (s.epoch) title.child(div().text_color(t.dim).child(`epoch ${s.epoch}`));
    const step = (id, label, by) => div().id(id).px(7).rounded(4).border(1).border_color(t.border).cursor_pointer()
      .text_color(zoomed(this.scale, by) === this.scale || zoomed(this.scale, by) < this.floor ? t.dim : t.foreground)
      .hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.setZoom(by, cx)).child(label);
    title.child(h_flex().gap(4).items_center()
      .child(step("zoom-out", "−", -ZOOM.step))
      .child(div().text_color(t.dim).child(`${Math.round(this.scale * 100)}%`))
      .child(step("zoom-in", "+", ZOOM.step)));
    title.child(div().font_semibold().text_color(waiting ? onTheme("#fabe3c", light) : t.dim)
      .child(`needs you: ${waiting}`));
    return v_flex().w_full().px(12).py(8).gap(5).border_b(1).border_color(t.border)
      .child(title)
      .child(h_flex().flex_wrap().gap(12).children(counts));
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
        .children(row.map((box) => this.node(box, plan.size, t, light))));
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
    return layer;
  }

  node(box, size, t, light) {
    const z = this.scale;
    const { node } = box;
    const look = stateLook(node.folded ? "done" : node.state);
    const color = onTheme(look.color, light);
    const selected = node.id === this.selected;
    const quiet = node.state === "waiting" || node.state === "done";
    const mark = div().font_family(MARK_FONT).text_size(Math.max(9, 14 * z)).text_color(color)
      .child(node.folded ? FOLDED_MARK : look.mark);
    if (node.state === "running") mark.id(`mark-${node.id}`).loop("opacity", { from: 0.35, to: 1, period: 1400 });
    const el = h_flex().id(`step-${node.id}`)
      .absolute().left(box.x).top(size.pad).w(box.w).h(box.h).text_size(Math.max(8, 12 * z))
      .px(8 * z).gap(6 * z).items_center().justify_center()
      .rounded(8).border(selected ? 2 : 1)
      .border_color(selected ? t.accent : quiet ? t.border : color)
      .bg(selected ? t.selected : t.raised).cursor_pointer()
      .hover((s) => s.bg(t.hover))
      .tooltip(`${titled(node)} — ${node.folded ? "done, folded" : look.label}`)
      .on_click((_e, cx) => this.select(selected ? null : node.id, cx))
      .child(mark)
      .child(div().min_w(0).truncate().text_color(node.state === "waiting" ? t.muted : t.foreground)
        .child(nodeName(node)));
    if (needsWord(node.state)) el.child(div().flex_shrink_0().font_semibold().text_color(color).child(look.label));
    if (node.kind === "gate") el.border_dashed();
    return el;
  }

  detailArea(d, t, light) {
    const { node } = d;
    const look = stateLook(node.folded ? "done" : node.state);
    const heading = (text) => div().pt(8).text_color(t.dim).font_semibold().child(text);
    const link = (side) => (other) => {
      const l = stateLook(other.folded ? "done" : other.state);
      return h_flex().id(`${side}-${other.id}`).gap(6).px(4).py(2).rounded(4).cursor_pointer()
        .hover((s) => s.bg(t.hover))
        .on_click((_e, cx) => this.select(other.id, cx))
        .child(div().font_family(MARK_FONT).text_color(onTheme(l.color, light)).child(other.folded ? FOLDED_MARK : l.mark))
        .child(div().min_w(0).truncate().child(nodeName(other)));
    };
    // A step with hundreds of neighbours lists the first of them.
    const some = (list, side) => [
      ...list.slice(0, LISTED).map(link(side)),
      ...(list.length > LISTED ? [div().px(4).text_color(t.muted).child(`and ${list.length - LISTED} more`)] : []),
    ];
    const items = d.items.map((i) => {
      const box = v_flex().gap(3).p(8).rounded(6).border(1).border_color(onTheme("#fabe3c", light))
        .child(div().font_semibold().child([i.type, i.item_kind, i.held_why].filter(Boolean).join(" · ")));
      for (const line of [i.title !== node.title && i.title, i.detail !== i.title && i.detail, i.cap]) {
        if (line) box.child(div().child(line));
      }
      const choices = i.options ?? i.actions;
      if (choices?.length) box.child(div().text_color(t.muted).child(`answers: ${choices.join(", ")}`));
      return box;
    });
    const list = v_flex().id("detail-scroll").size_full().min_h(0).p(10).gap(4)
      .overflow_y_scrollbar().track_scroll(this.side)
      .child(h_flex().gap(6).items_center()
        .child(div().font_family(MARK_FONT).text_size(14).text_color(onTheme(look.color, light))
          .child(node.folded ? FOLDED_MARK : look.mark))
        .child(div().flex_1().font_semibold().text_color(onTheme(look.color, light))
          .child(node.folded ? "done, folded" : look.label))
        .child(div().id("detail-close").px(6).rounded(4).cursor_pointer().text_color(t.muted)
          .hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.select(null, cx)).child("✕")))
      .child(div().text_size(14).child(node.title || nodeName(node)))
      .child(div().text_color(t.dim).child([node.kind ?? "task", !node.folded && node.key, `layer ${node.layer}`].filter(Boolean).join(" · ")));
    if (items.length && this.onSelect) list.child(heading("Needs you")).child(div().text_color(t.muted).child("Answered below the drawing."));
    else if (items.length) list.child(heading("Needs you")).children(items);
    if (d.needs.length) list.child(heading(`Needs (${d.needs.length})`)).children(some(d.needs, "needs"));
    if (d.unblocks.length) list.child(heading(`Unblocks (${d.unblocks.length})`)).children(some(d.unblocks, "unblocks"));
    // The snapshot gives a folded step's id and nothing to name it by.
    if (node.folded) {
      list.child(div().pt(8).text_color(t.muted)
        .child(`${node.folded.count} finished steps, drawn as one.`));
    }
    return div().w(SIDE).flex_shrink_0().min_h(0).border_l(1).border_color(t.border).bg(t.chrome)
      .child(list);
  }
}
