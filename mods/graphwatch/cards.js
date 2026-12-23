// The pieces the panel and the graph tab draw the same way: buttons, pills, the
// rounded sections and a step's details.

import { div } from "gpui-kit";
import { v_flex, h_flex } from "gpui-base";

/** `on(cx)` is given the click's context. A disabled button takes no click. */
export function button(id, label, t, on, { primary = false, off = false, wide = false, small = false } = {}) {
  const el = h_flex().id(id).h(small ? 22 : 28).px(small ? 8 : 12).flex_none().items_center().justify_center()
    .rounded(8).border(1).border_color(primary && !off ? t.solid : t.input)
    .bg(primary && !off ? t.solid : t.raised)
    .text_color(off ? t.dim : primary ? t.solid_foreground : t.foreground)
    .child(label);
  if (wide) el.w_full();
  if (!off) el.cursor_pointer().hover((s) => s.opacity(0.85)).on_click((_e, cx) => on(cx));
  return el;
}

/** A tinted label: a step's state. `color` is #rrggbb, or a theme colour. */
export function pill(label, color) {
  const tint = /^#[0-9a-f]{6}$/i.test(color) ? `${color}29` : null;
  const el = h_flex().flex_none().px(9).py(3).rounded(8).text_color(color).font_semibold().child(label);
  return tint ? el.bg(tint) : el.border(1).border_color(color);
}

/** A rounded section under its uppercase label, with how many it holds. */
export function section(t, title, children, count) {
  return v_flex().w_full().flex_none().gap(4).px(12).py(10).rounded(14).border(1).border_color(t.border)
    .child(div().w_full().text_size(10).font_semibold().text_color(t.dim)
      .child(count === undefined ? title.toUpperCase() : `${title.toUpperCase()} · ${count}`))
    .children(children);
}

const text = (value) => (typeof value === "string" ? value.trim() : "");
const clip = (s, n = 600) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

/**
 * What `nodes show` says about a step, as sections: its description, what it is
 * accepted on, the last run's report and every run. `info` is
 * { node, runs, error }, or null before the read.
 */
export function stepSections(t, info) {
  if (!info) return [div().w_full().text_color(t.dim).child("Reading the step…")];
  if (info.error) return [div().w_full().text_color(t.blocked).child(info.error)];
  const node = info.node ?? {};
  const line = (s, color) => div().w_full().text_color(color ?? t.muted).child(clip(s));
  const out = [];
  if (text(node.description)) out.push(line(text(node.description), t.foreground));
  const accept = Array.isArray(node.data?.acceptance) ? node.data.acceptance.map(String) : [];
  if (accept.length) out.push(section(t, "Acceptance", accept.map((a) => line(`• ${a}`, t.foreground)), accept.length));
  const runs = [...(info.runs ?? [])].sort((a, b) => (a.attempt ?? 0) - (b.attempt ?? 0));
  const last = runs[runs.length - 1];
  const proof = [text(last?.error), text(last?.data?.report)].filter((s, i, all) => s && all.indexOf(s) === i);
  if (last) {
    out.push(section(t, "Proof", proof.length ? proof.map((s) => line(s, s === text(last.error) ? t.blocked : t.foreground))
      : [line("No proof on the latest run.")]));
    out.push(section(t, "History", runs.slice(-8).reverse().map((r) =>
      line(`attempt ${r.attempt} · ${r.status}${text(r.data?.runner) ? ` · ${text(r.data.runner)}` : ""}`)), runs.length));
  }
  if (info.where) {
    out.push(section(t, "Worked in", [line(info.where.cwd, t.foreground),
      ...(info.where.scratch ? [line("A scratch folder: no checkout of a repo was used for this step.")] : [])]));
  }
  return out;
}
