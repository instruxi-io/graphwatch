// The pure half of what moves in the drawing. Only one-off transitions: anything
// that repeats redraws the whole window for as long as it is on screen.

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
