// Planning from a prompt, with `gwlite plan`: the planner and model are Lite's
// own, each step is one short command, and nothing is saved as a graph until it
// is accepted. Nothing is ever run. No imports.

export const POLL_DRAFT_MS = 2000;
export const COSTS = "Planning uses the model connected in Graph Watch Lite, which may cost money. Nothing is run.";
export const TOO_OLD = "This Graph Watch Lite is too old to plan from a description. Update it, or import a file.";
export const ONLY_LITE = "Planning from a description works with Lite on this computer only.";

export const working = (view) => view?.state === "queued" || view?.state === "running";

/** `words` is what follows `plan`: the flags are first, so a person's words can follow `--`. */
export const planArgs = (liteHome, ...words) => ["plan", "--json", "--home", liteHome, ...words];

export function parseDraft(stdout) {
  let v;
  try {
    v = JSON.parse(stdout);
  } catch {
    throw new Error("gwlite's answer could not be read.");
  }
  if (!v?.id || !v.state) throw new Error("gwlite's answer could not be read.");
  return { ...v, steps: v.steps ?? [] };
}

export function planError(r) {
  const text = String(r.stderr || r.stdout || "").trim();
  if (/unknown command "plan"/.test(text)) return TOO_OLD;
  return text.replace(/^gwlite( plan)?: /, "").split("\n")[0] || `gwlite exited ${r.code}`;
}

export function stateLine(view) {
  const calls = view.model_calls ? ` · ${view.model_calls} model call${view.model_calls === 1 ? "" : "s"}` : "";
  const tokens = (view.input_tokens ?? 0) + (view.output_tokens ?? 0);
  const used = `${calls}${tokens ? ` · ${tokens} tokens` : ""}`;
  const said = {
    queued: "Waiting for the planner…",
    running: "Planning… this can take a few minutes.",
    ready: "Drafted. Nothing is saved yet.",
    question: "The planner needs an answer.",
    failed: "Planning failed.",
    cancelled: "Cancelled.",
    accepted: "Saved.",
  }[view.state] ?? view.state;
  return `${said}${used}`;
}
