// The pure half of what moves in the drawing. One-off transitions, and one thing
// that repeats: the running mark turns, a few frames a second. A continuous
// animation redraws the whole window for as long as it is on screen, so no other
// is used.

/** The running mark, a quarter turn at a time. */
export const RUNNING_FRAMES = ["◐", "◓", "◑", "◒"];
export const RUNNING_MS = 280;
// Each turn redraws the window, and a large plan costs more to draw, so it turns slower.
export const LARGE_PLAN = 50;
export const LARGE_RUNNING_MS = 600;
export function markOn(el, mark, still, steps = 0) {
  return !still && mark === RUNNING_FRAMES[0]
    ? el.frames(RUNNING_FRAMES, steps > LARGE_PLAN ? LARGE_RUNNING_MS : RUNNING_MS)
    : el.child(mark);
}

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
