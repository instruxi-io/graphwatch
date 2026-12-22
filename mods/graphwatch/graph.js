// The plan graph, drawn natively in graphwatch's layers look: top to bottom,
// prerequisites above, one mark and colour per state. Click a step for its
// details at the side; the wheel scrolls.
//
//   init:    this.graph = cx.new(PlanGraph, { snapshot });
//   refresh: this.graph.set_props({ snapshot });
//   render:  div().flex_1().min_h(0).child(this.graph)
//
// `snapshot` is `graphwatch snapshot <graph> --json`, parsed; null before the
// first read. The view starts no processes and writes nothing.

import { View, div, PathBuilder, Background } from "gpui-kit";
import { v_flex, h_flex, ScrollHandle, Scrollbar } from "gpui-base";
import { theme, settings } from "herdr";
import {
  ZOOM, FOLDED_MARK, zoomed, layout, detail, focusRow, headerCounts, stateLook, needsWord,
  nodeName, onTheme, isLight,
} from "./graph-layout.js";

const titled = (node) => node.title && node.title !== nodeName(node)
  ? `${nodeName(node)}: ${node.title}` : nodeName(node);
const SIDE = 280;
const MARK_FONT = "JetBrains Mono";
const EDGE = {
  feeding: { color: "#fcba1e", light: "#b98200", width: 2 },
  settled: { color: "#28645a", light: "#8fc3b6", width: 1.5, dash: [2, 3] },
  released: { color: "#787e96", light: "#8a90a6", width: 1.5, dash: [5, 4] },
  idle: { color: "#4a4d64", light: "#c3c6d2", width: 1.5 },
};

export class PlanGraph extends View {
  init(props, _cx) {
    this.selected = null;
    this.width = 0;
    this.zoom = 1;
    this.scroll = ScrollHandle.new();
    this.side = ScrollHandle.new();
    this.take(props);
  }

  update(props) {
    this.take(props);
  }

  take(props) {
    const snapshot = props?.snapshot ?? null;
    const plan = snapshot ? `${snapshot.graph?.id}@${snapshot.epoch}` : null;
    this.snapshot = snapshot;
    if (plan !== this.plan) {
      // Another plan or epoch: nothing stays selected, and it scrolls afresh.
      // A refresh of the same one keeps both.
      this.plan = plan;
      this.selected = null;
      this.target = snapshot ? this.firstTarget() : null;
      this.pending = !!snapshot;
      this.reveal();
    }
  }

  // The first layer with work, and the first such step in it.
  firstTarget() {
    const plan = this.arrange();
    const row = plan.rows[focusRow(plan)] ?? [];
    const busy = row.find((box) => ["running", "ready", "decide"].includes(box.node.state));
    return (busy ?? row[Math.floor(row.length / 2)])?.node.id ?? null;
  }

  // Scrolls to the target once there is a width to lay out in. The scroll area
  // moves only to show a child, so an unseen one the size of the screen is put
  // around the target and asked for.
  reveal() {
    if (!this.pending || !this.width) return;
    this.pending = false;
    // It comes after the edge drawing and the layer rows.
    this.scroll.scroll_to_item(this.arrange().rows.length + 1);
  }

  setZoom(by, cx) {
    this.zoom = zoomed(this.zoom, by);
    this.pending = true;
    this.reveal();
    cx.notify();
  }

  arrange(width = 0) {
    return layout(this.snapshot, width, this.zoom);
  }

  select(id, cx) {
    this.selected = id;
    if (id) {
      this.target = id;
      this.pending = true;
      this.reveal();
    }
    cx.notify();
  }

  render(_cx) {
    const t = theme();
    const root = v_flex().id("plan-graph").size_full().bg(t.surface).text_color(t.foreground).text_size(12)
      .on_size_change((size, cx) => {
        const width = Math.round(size.width / (settings()?.zoom || 1));
        if (width !== this.width) {
          this.width = width;
          this.reveal();
          cx.notify();
        }
      });
    if (!this.snapshot) return root.p(12).child(div().text_color(t.muted).child("No plan to draw yet."));
    const light = isLight(t.surface);
    const side = this.selected ? SIDE : 0;
    const plan = this.arrange(Math.max(0, this.width - side - (this.width ? 2 : 0)));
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
      .text_color(zoomed(this.zoom, by) === this.zoom ? t.dim : t.foreground)
      .hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.setZoom(by, cx)).child(label);
    title.child(h_flex().gap(4).items_center()
      .child(step("zoom-out", "−", -ZOOM.step))
      .child(div().text_color(t.dim).child(`${Math.round(this.zoom * 100)}%`))
      .child(step("zoom-in", "+", ZOOM.step)));
    title.child(div().font_semibold().text_color(waiting ? onTheme("#fabe3c", light) : t.dim)
      .child(`needs you: ${waiting}`));
    return v_flex().w_full().px(12).py(8).gap(5).border_b(1).border_color(t.border)
      .child(title)
      .child(h_flex().flex_wrap().gap(12).children(counts));
  }

  canvas(plan, t, light) {
    const rows = plan.rows.map((row) =>
      div().relative().flex_shrink_0().w(plan.width).h(plan.size.rowH)
        .children(row.map((box) => this.node(box, plan.size, t, light))));
    // The scroll area takes its size from the box around it, never its content.
    const area = v_flex().id("graph-scroll").size_full().relative().items_start()
      .overflow_scroll().track_scroll(this.scroll)
      .child(this.edges(plan, t, light))
      .children(rows)
      .child(this.around(plan));
    return div().flex_1().min_w(0).min_h(0).relative().overflow_hidden()
      .child(area)
      .child(Scrollbar.new("graph-scroll").absolute().inset_0());
  }

  // The unseen child reveal() asks for.
  around(plan) {
    const box = plan.at.get(this.target);
    const marker = div().absolute();
    if (!box) return marker.top(0).left(0).w(1).h(1);
    const room = Math.max(box.w, this.width - (this.selected ? SIDE : 0) - 24);
    const left = Math.max(0, Math.min(box.x + box.w / 2 - room / 2, plan.width - room));
    const top = box.row * plan.size.rowH;
    return marker.top(top).left(left).w(room).h(Math.min(2 * plan.size.rowH, plan.height - top));
  }

  // One path for each kind of edge, under the steps. The selected step's edges
  // are drawn again on top in the accent colour.
  edges(plan, t, light) {
    const curve = (path, e) => {
      const mid = e.y2 - (plan.size.rowH - plan.size.h) / 2;
      // A long edge drops to the layer above its end before it turns.
      return path.move_to(e.x1, e.y1).cubic_bezier_to(e.x2, e.y2, e.x1, mid, e.x2, mid);
    };
    const paint = (list, color, width, dash) => {
      let path = PathBuilder.stroke(width);
      if (dash) path = path.dash_array(dash);
      for (const e of list) path = curve(path, e);
      return window.paint_path(path.build(), Background.solid(color))
        .absolute().top(0).left(0).w(plan.width).h(plan.height);
    };
    const layer = div().absolute().top(0).left(0).w(plan.width).h(plan.height);
    for (const [kind, look] of Object.entries(EDGE)) {
      const list = plan.edges.filter((e) => e.kind === kind);
      if (list.length) layer.child(paint(list, light ? look.light : look.color, look.width, look.dash));
    }
    const mine = plan.edges.filter((e) => e.above === this.selected || e.below === this.selected);
    if (mine.length) layer.child(paint(mine, t.accent, 2.5));
    return layer;
  }

  node(box, size, t, light) {
    const z = this.zoom;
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
    if (items.length) list.child(heading("Needs you")).children(items);
    if (d.needs.length) list.child(heading(`Needs (${d.needs.length})`)).children(d.needs.map(link("needs")));
    if (d.unblocks.length) list.child(heading(`Unblocks (${d.unblocks.length})`)).children(d.unblocks.map(link("unblocks")));
    // The snapshot gives a folded step's id and nothing to name it by.
    if (node.folded) {
      list.child(div().pt(8).text_color(t.muted)
        .child(`${node.folded.count} finished steps, drawn as one.`));
    }
    return div().w(SIDE).flex_shrink_0().min_h(0).border_l(1).border_color(t.border).bg(t.chrome)
      .child(list);
  }
}
