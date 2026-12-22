// What `herdr-app check` draws: every part of the panel, and no process run.

import { small } from "./graph-samples.js";

export function sample(panel) {
  panel.tools = { graphwatch: "graphwatch", gwlite: "gwlite", liteHome: "/sample", userHome: "/sample" };
  panel.lite = { running: true, port: 7717, reason: "" };
  panel.graphs = [{ id: "g1", slug: "sample", name: "Sample plan", folder: "Clients/Acme" }, { id: "g2", slug: "other", name: "Other plan", folder: "" }];
  panel.loaded = true;
  panel.selected = "g1";
  panel.nodes = {
    g1: [{ status: "done" }, { status: "running" }, { status: "active", work_state: "looking_for_work" }, { status: "blocked", work_state: "not_yet_available" }],
  };
  panel.counts = {
    g1: {
      at: 1,
      error: "",
      items: [
        { type: "gate", id: "n1", node: "ship", title: "Ship it?", options: ["ship", "hold"] },
        { type: "gate", id: "n2", node: "later", title: "No options here" },
        { type: "review", id: "r1", item_kind: "node_over_cap", node: "long-step", detail: "max_turns 1 exceeded", cap: "turns 2 of 1", actions: ["continue", "split"] },
        { type: "review", id: "r2", item_kind: "unheard_of", node: "odd" },
        { type: "held", id: "n3", node: "waits", detail: "held with no review item" },
      ],
    },
  };
  panel.confirm = { item: "n1", graph: "g1", gen: panel.gen, args: [], sentence: "Decide “ship” on ship?" };
  panel.errors = { r1: "409 sample: what a refused answer looks like" };
}

/** The graph tab's: a small plan and its two questions. */
export function sampleGraph(panel) {
  const data = small();
  panel.tools = { graphwatch: "graphwatch", gwlite: "gwlite", liteHome: "/sample", userHome: "/sample" };
  panel.lite = { running: true, port: 7717, reason: "" };
  panel.counts = { [panel.selected]: { at: 1, error: "", items: data.needs_you } };
  return data;
}
