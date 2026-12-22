// Sample snapshots in the shape `graphwatch snapshot <graph> --json` gives.
// Used by the tests and for drawing without a server.

const node = (id, key, state, layer, order, kind = "task", title = key) =>
  ({ id, key, title, kind, state, layer, order, folded: null });
const count = (nodes) => nodes.reduce((c, n) => {
  if (n.folded) c.done = (c.done ?? 0) + n.folded.count;
  else c[n.state] = (c[n.state] ?? 0) + 1;
  return c;
}, Object.fromEntries(["done", "running", "ready", "waiting", "failed", "review", "decide", "held", "over_cap"].map((k) => [k, 0])));

// Every state once, with a gate to decide and a review.
export function small() {
  const nodes = [
    node("plan", "plan-scope", "done", 0, 0, "task", "Agree the scope"),
    node("schema", "schema", "done", 1, 0),
    node("api", "api-routes", "running", 1, 1),
    node("docs", "docs", "ready", 1, 2),
    node("signoff", "sign-off", "decide", 2, 0, "gate"),
    node("tests", "integration-tests", "review", 2, 1),
    node("migrate", "migrate-data", "failed", 2, 2),
    node("budget", "load-test", "over_cap", 2, 3),
    node("freeze", "freeze-gate", "held", 3, 0, "gate"),
    node("ship", "ship", "waiting", 4, 0),
    node("lint", "lint", "verifying", 3, 1),
    node("legacy", "legacy-shim", "cancelled", 3, 2),
  ];
  const e = (from, to) => ({ from, to });
  return {
    graph: { id: "g-sample", title: "Sample plan" },
    epoch: 1,
    counts: count(nodes),
    needs_you: [
      { type: "gate", kind: "gate", id: "signoff", node: "sign-off", title: "sign-off", options: ["approve", "reject"], age: "-" },
      { type: "review", kind: "review", id: "rv-1", item_kind: "verdict_pending", node: "integration-tests",
        detail: "votes 1+ 1- 1?", actions: ["approve", "reject", "rejudge"], age: "3m" },
    ],
    nodes,
    edges: [
      e("plan", "schema"), e("plan", "api"), e("plan", "docs"), e("schema", "signoff"), e("api", "tests"),
      e("schema", "migrate"), e("api", "budget"), e("signoff", "freeze"), e("tests", "freeze"),
      e("freeze", "ship"), e("docs", "ship"), e("tests", "lint"), e("migrate", "legacy"),
    ],
  };
}

// Forty steps as drawn: a folded group of finished work, then a plan in motion.
export function forty() {
  const names = ["ingest", "parse", "index", "auth", "quota", "cache", "queue", "export", "audit", "notify"];
  const widths = [1, 3, 5, 6, 7, 6, 5, 4, 2, 1];
  const nodes = [], edges = [];
  let prev = [];
  widths.forEach((width, layer) => {
    const row = [];
    for (let k = 0; k < width; k++) {
      const id = `n${nodes.length + 1}`;
      let state = layer < 3 ? "done" : layer === 3 ? ["done", "done", "running", "done", "failed", "running"][k]
        : layer === 4 ? ["ready", "running", "waiting", "ready", "waiting", "review", "decide"][k] : "waiting";
      const gate = (layer === 4 && k === 6) || (layer === 8 && k === 1);
      const n = node(id, `${names[(nodes.length) % names.length]}-${nodes.length + 1}`, state, layer, k, gate ? "gate" : "task");
      nodes.push(n);
      row.push(n);
      if (prev.length) {
        const at = Math.round((k * (prev.length - 1)) / Math.max(width - 1, 1));
        edges.push({ from: prev[at].id, to: id });
        if (k % 3 === 1 && prev[at + 1]) edges.push({ from: prev[at + 1].id, to: id });
      }
    }
    prev = row;
  });
  const members = Array.from({ length: 12 }, (_, i) => `old-${i + 1}`);
  nodes[0] = { ...nodes[0], id: "group:old-1", key: "×12 setup", title: "×12 setup", folded: { count: 12, members } };
  for (const e of edges) if (e.from === "n1") e.from = "group:old-1";
  return {
    graph: { id: "g-forty", title: "Forty-step rollout" },
    epoch: 2,
    counts: count(nodes),
    needs_you: [
      { type: "gate", kind: "gate", id: nodes.find((n) => n.state === "decide").id, node: nodes.find((n) => n.state === "decide").key, title: "Release?", options: ["go", "stop"] },
      { type: "review", kind: "review", id: "rv-9", node: nodes.find((n) => n.state === "review").key, detail: "weak criterion", actions: ["accept", "rejudge"] },
    ],
    nodes,
    edges,
  };
}
