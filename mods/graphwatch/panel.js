// The panel's state and what changes it: reading, starting Lite, answering.
// The window is handed in as `host`, so this runs under `node --test` too.
//
// host: exec(cmd, args, opts), hc(args), readTextFile(path), health(port),
//       sleep(ms), now(), saved(), save(list)

import * as m from "./model.js";
import { locate, probeLite, startLite } from "./lite.js";

export class Panel {
  constructor(host, changed = () => {}, endpointId = "lite") {
    this.host = host;
    this.changed = changed;
    this.gen = 0; // bumped when the endpoint changes: what was read for the old one is dropped
    this.tools = null;
    this.lite = null;
    this.endpointId = endpointId;
    this.busy = false;
    this.again = false;
    this.starting = false;
    this.answering = false;
    this.startError = "";
    this.forget();
  }

  forget() {
    this.graphs = [];
    this.loaded = false;
    this.graphsError = "";
    this.counts = {}; // graph id -> { items, at, error }
    this.selected = "";
    this.chosen = false;
    this.nodes = {}; // graph id -> `nodes --json`
    this.confirm = null;
    this.errors = {}; // item id -> why its answer was not taken
    this.message = "";
  }

  endpoints() {
    return m.endpoints(this.host.saved());
  }

  endpoint() {
    const all = this.endpoints();
    return all.find((e) => e.id === this.endpointId) ?? all[0];
  }

  flags() {
    return m.endpointFlags(this.endpoint(), {
      lite: this.lite,
      liteHome: this.tools?.liteHome ?? "",
      userHome: this.tools?.userHome ?? "",
    });
  }

  setEndpoint(id) {
    if (id === this.endpointId) return Promise.resolve();
    this.endpointId = id;
    this.gen++;
    this.forget();
    this.changed();
    return this.tick();
  }

  addEndpoint(fields) {
    const why = m.endpointError(fields);
    if (why) return why;
    const saved = this.host.saved() ?? [];
    const made = m.newEndpoint(saved, fields);
    this.host.save([...saved, made]);
    this.setEndpoint(made.id);
    return "";
  }

  removeEndpoint(id) {
    this.host.save((this.host.saved() ?? []).filter((e) => e && e.id !== id));
    return this.setEndpoint("lite");
  }

  select(graph) {
    this.selected = graph;
    this.chosen = true;
    this.confirm = null;
    this.message = "";
    this.changed();
    return this.tick();
  }

  async graphwatch(args) {
    return this.host.exec(this.tools.graphwatch, args, { timeout: 30000 });
  }

  /** One pass of reading. A pass asked for while one runs is done after it. */
  async tick() {
    if (this.busy) {
      this.again = true;
      return;
    }
    this.busy = true;
    try {
      do {
        this.again = false;
        await this.read();
      } while (this.again);
    } finally {
      this.busy = false;
      this.changed();
    }
  }

  async read() {
    const gen = this.gen;
    try {
      // Looked for again while something is missing: it may be installed meanwhile.
      if (!this.tools?.graphwatch || !this.tools?.gwlite) this.tools = await locate(this.host);
      this.lite = await probeLite(this.host, this.tools.liteHome);
      if (gen !== this.gen || !this.tools.graphwatch) return;
      const { flags, error } = this.flags();
      if (error) {
        this.graphs = [];
        this.counts = {};
        this.confirm = null;
        this.loaded = false;
        this.graphsError = this.endpoint().kind === "lite" ? "" : error;
        return;
      }
      const r = await this.graphwatch(m.graphsArgs(flags));
      if (gen !== this.gen) return;
      if (r.code !== 0) {
        this.graphsError = m.said(r);
        return;
      }
      this.graphs = m.parseGraphs(r.stdout);
      this.loaded = true;
      this.graphsError = "";
      if (!this.graphs.some((g) => g.id === this.selected)) {
        this.selected = "";
        this.chosen = false;
      }
      await Promise.all(m.dueGraphs(this.graphs, this.counts, this.selected).map((id) => this.readInbox(id, flags, gen)));
      if (gen !== this.gen) return;
      if (!this.chosen) this.selected = m.sortGraphs(this.graphs, this.counts)[0]?.id ?? "";
      if (this.selected) await this.readNodes(this.selected, flags, gen);
    } catch (e) {
      if (gen === this.gen) this.graphsError = String(e?.message ?? e);
    }
  }

  async readInbox(graph, flags, gen) {
    const at = this.host.now();
    let next;
    try {
      const r = await this.graphwatch(m.inboxArgs(graph, flags));
      next = r.code === 0 ? { items: JSON.parse(r.stdout), at, error: "" } : { ...this.counts[graph], at, error: m.said(r) };
    } catch (e) {
      next = { ...this.counts[graph], at, error: String(e?.message ?? e) };
    }
    if (gen !== this.gen) return;
    this.counts[graph] = next;
    // A question that is gone takes its pending confirm with it.
    if (this.confirm?.graph === graph && next.items && !next.items.some((i) => i.id === this.confirm.item)) this.confirm = null;
    this.changed();
  }

  async readNodes(graph, flags, gen) {
    const r = await this.graphwatch(m.nodesArgs(graph, flags));
    if (gen === this.gen && r.code === 0) this.nodes[graph] = JSON.parse(r.stdout);
  }

  async startLite() {
    if (this.starting || !this.tools?.gwlite) return;
    this.starting = true;
    this.startError = "";
    this.changed();
    try {
      this.lite = await startLite(this.host, this.tools);
    } catch (e) {
      this.startError = String(e?.message ?? e);
    }
    this.starting = false;
    this.changed();
    return this.tick();
  }

  /** A button press: nothing is sent until it is confirmed. */
  ask(item, button, values) {
    delete this.errors[item.id];
    this.message = "";
    try {
      const plan = m.answerPlan(this.selected, item, button, values);
      this.confirm = { ...plan, item: item.id, graph: this.selected, gen: this.gen };
    } catch (e) {
      this.confirm = null;
      this.errors[item.id] = String(e?.message ?? e);
    }
    this.changed();
  }

  cancel() {
    this.confirm = null;
    this.changed();
  }

  async answer() {
    const c = this.confirm;
    if (!c || this.answering || c.gen !== this.gen) return;
    this.answering = true;
    this.changed();
    try {
      const { flags, error } = this.flags();
      if (error) throw new Error(error);
      const r = await this.graphwatch([...c.args, ...flags]);
      if (c.gen === this.gen) {
        if (r.code === 0) this.message = r.stdout.trim().split("\n").slice(0, 3).join("\n");
        else this.errors[c.item] = m.said(r);
      }
    } catch (e) {
      if (c.gen === this.gen) this.errors[c.item] = String(e?.message ?? e);
    }
    this.answering = false;
    if (this.confirm === c) this.confirm = null;
    this.changed();
    return this.tick();
  }

  /** The command that opens the selected graph's live view. */
  watch(spaces) {
    const { flags, error } = this.flags();
    if (error || !this.selected || !this.tools?.graphwatch) return null;
    return m.openPlan(m.watchArgv(this.tools.graphwatch, this.selected, flags), spaces);
  }
}
