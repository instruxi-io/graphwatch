// The pure half of what moves in the drawing. Herdr runs `loop`, `frames` and
// `transition` natively, so nothing here needs a clock of its own.

// Points `spacing` pixels apart along an edge's pieces, in the direction of
// travel. `curve` gives a piece's four control points.
export function along(segs, curve, spacing = 14, max = 16) {
  const out = [];
  let left = spacing / 2;
  for (const seg of segs) {
    const [p0, p1, p2, p3] = curve(seg);
    let from = p0;
    for (let i = 1; i <= 24; i++) {
      const t = i / 24, u = 1 - t;
      const to = [0, 1].map((k) => u * u * u * p0[k] + 3 * u * u * t * p1[k] + 3 * u * t * t * p2[k] + t * t * t * p3[k]);
      let length = Math.hypot(to[0] - from[0], to[1] - from[1]);
      while (length >= left) {
        const f = left / length;
        from = [from[0] + (to[0] - from[0]) * f, from[1] + (to[1] - from[1]) * f];
        length -= left;
        left = spacing;
        out.push(from);
        if (out.length === max) return out;
      }
      left -= length;
      from = to;
    }
  }
  return out;
}

const straight = (x0, y0, x1, y1) => [[x0, y0], [x0, y0], [x1, y1], [x1, y1]];
// A piece of a Layers edge: [x0, y0, x1, y1, bend?].
export const layerCurve = ([x0, y0, x1, y1, bend = (y0 + y1) / 2]) =>
  x0 === x1 && y0 !== y1 ? straight(x0, y0, x1, y1) : [[x0, y0], [x0, bend], [x1, bend], [x1, y1]];
// A piece of a Branch or Mycelium line: two ends, and its two controls if any.
export const lineCurve = ([x0, y0, x1, y1, ax, ay, bx, by]) =>
  ax !== undefined ? [[x0, y0], [ax, ay], [bx, by], [x1, y1]]
    : x0 === x1 || y0 === y1 ? straight(x0, y0, x1, y1)
      : [[x0, y0], [x0, (y0 + y1) / 2], [x1, (y0 + y1) / 2], [x1, y1]];

// The glyphs dot `i` shows in turn: a head that steps to the next dot each
// frame, with a short tail behind it, so the light runs one way down the edge.
export const chase = (i, period = 5) => Array.from({ length: period }, (_, frame) => {
  const behind = (((frame - i) % period) + period) % period;
  return behind === 0 ? "●" : behind === 1 ? "•" : " ";
});

// The steps whose state differs between two readings of one plan.
export function changedSteps(before, after) {
  const was = new Map((before?.nodes ?? []).map((n) => [n.id, n.state]));
  return (after?.nodes ?? []).filter((n) => was.has(n.id) && was.get(n.id) !== n.state).map((n) => n.id);
}

// One line of the run history, the same from one reading to the next.
export const lineKey = (entry) => `${entry.id}|${entry.when}|${entry.what}`;

// Whether the desktop asks for less movement. Herdr does not report it, so the
// system's own setting is read once. Unknown means motion is wanted.
export async function reducedMotion(exec) {
  const ask = async (cmd, args, means) => {
    try {
      const r = await exec(cmd, args, { timeout: 4000 });
      return r.code === 0 && r.stdout.trim() === means;
    } catch {
      return false;
    }
  };
  return (await ask("gsettings", ["get", "org.gnome.desktop.interface", "enable-animations"], "false"))
    || (await ask("defaults", ["read", "com.apple.universalaccess", "reduceMotion"], "1"));
}
