// The panel's state and what changes it: reading, starting Lite, answering.
// The window is handed in as `host`, so this runs under `node --test` too.
//
// host: exec(cmd, args, opts), hc(args), readTextFile(path), health(port),
//       sleep(ms), now(), saved(), save(list), closed(), saveClosed(map),
//       openTabs()

import * as m from "./model.js";
import { locate, probeLite, startLite } from "./lite.js";

/** Confirm is not taken this soon after the question: a double click's second press. */
export const CONFIRM_MS = 500;

/** The longest the clock waits after a slow read before the next. */
export const MAX_WAIT_MS = 30000;

const STALE = "This could not be read just now, so nothing can be answered until it is.";

const MOVED = "Where this would go has changed (Lite moved, or the endpoint was edited). Nothing was sent; try again.";

export const NO_SNAPSHOT = "This graphwatch has no `snapshot` command, so it cannot draw a plan natively. Use Terminal view, or update graphwatch.";

const NO_SPACE = "Open a space on this computer first: the graph tab goes in one.";

const noSnapshot = (r) => /unknown command "snapshot"/.test(r.stderr);

const GONE = "The endpoint this tab was opened for has been removed or changed. Close the tab and open the graph from the panel again.";

// The snapshot each pinned panel read last, kept off its properties: the app
// copies what a view can reach before an update and gives up past 10,000 objects.
const snapshots = new WeakMap();

export class Panel {
  /** `pin` ({ graph, name, base, keyFile }) holds this panel to one graph of one endpoint, for the graph tab. */
  constructor(host, changed = () => {}, endpointId = "lite", pin = null) {
    this.host = host;
    this.changed = changed;
    this.pin = pin;
    this.gen = 0; // bumped when the endpoint changes: what was read for the old one is dropped
    this.tools = null;
    this.lite = null;
    this.endpointId = endpointId;
    this.busy = false;
    this.again = false;
    this.nextAt = 0; // when the clock may read again
    this.stamp = 0; // bumped around an answer: what a read started before it says is dropped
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
    snapshots.delete(this);
    if (this.pin) {
      this.selected = this.pin.graph;
      this.chosen = true;
      this.graphs = [{ id: this.pin.graph, slug: "", name: this.pin.name, folder: "" }];
    }
  }

  /** The pinned graph's last snapshot as { data, text }, or null. */
  snapshot() {
    return snapshots.get(this) ?? null;
  }

  endpoints() {
    return m.endpoints(this.host.saved());
  }

  endpoint() {
    const all = this.endpoints();
    const found = all.find((e) => e.id === this.endpointId);
    if (!this.pin) return found ?? all[0];
    // An id is used again after a removal, so the address has to match too:
    // a tab never moves to another server by itself.
    if (found && found.base === this.pin.base && found.keyFile === this.pin.keyFile) return found;
    return { id: this.endpointId, name: "a removed endpoint", kind: "gone", base: "", keyFile: "" };
  }

  flags() {
    if (this.endpoint().kind === "gone") return { error: GONE };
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

  /** The folders closed in this endpoint's tree; all are open until closed. */
  closedFolders() {
    return new Set(this.host.closed()?.[this.endpoint().id] ?? []);
  }

  toggle(path) {
    const closed = this.closedFolders();
    if (!closed.delete(path)) closed.add(path);
    this.host.saveClosed({ ...this.host.closed(), [this.endpoint().id]: [...closed] });
    this.changed();
  }

  async graphwatch(args) {
    return this.host.exec(this.tools.graphwatch, args, { timeout: 30000 });
  }

  /** Whether the clock may start a pass: none runs, and a slow one has had its own length of rest. */
  due() {
    return !this.busy && this.host.now() >= this.nextAt;
  }

  /** The clock's pass. Unlike one a person asked for, it is never queued. */
  poll() {
    return this.due() ? this.tick() : Promise.resolve();
  }

  /** Whether what would be answered is older than a read that failed. */
  stale(graph) {
    return Boolean(this.graphsError || this.counts[graph]?.error);
  }

  /** A read failed: it is shown, and a pending question is not left to be confirmed. */
  failed(message) {
    this.graphsError = message;
    this.confirm = null;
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
        const from = this.host.now();
        await this.read();
        const to = this.host.now();
        this.nextAt = to + Math.min(to - from, MAX_WAIT_MS);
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
      if (this.pin) return await this.readSnapshot(this.pin.graph, flags, gen);
      const r = await this.graphwatch(m.graphsArgs(flags));
      if (gen !== this.gen) return;
      if (r.code !== 0) {
        this.failed(m.said(r));
        return;
      }
      this.graphs = m.parseGraphs(r.stdout);
      this.loaded = true;
      this.graphsError = "";
      if (!this.graphs.some((g) => g.id === this.selected)) {
        this.selected = "";
        this.chosen = false;
      }
      await Promise.all(m.dueGraphs(this.graphs, this.counts, this.selected, m.PER_PASS, m.FIRST_PASS).map((id) => this.readInbox(id, flags, gen)));
      if (gen !== this.gen) return;
      // A plan with something to answer is not switched away from, clicked or not.
      if (!this.chosen && !this.counts[this.selected]?.items?.length) this.selected = m.sortGraphs(this.graphs, this.counts)[0]?.id ?? "";
      if (this.selected) await this.readNodes(this.selected, flags, gen);
    } catch (e) {
      if (gen === this.gen) this.failed(String(e?.message ?? e));
    }
  }

  /** The graph tab's read: the drawing and its needs-you list in one. */
  async readSnapshot(graph, flags, gen) {
    const stamp = this.stamp;
    const r = await this.graphwatch(m.snapshotArgs(graph, flags));
    if (gen !== this.gen || stamp !== this.stamp) return;
    if (r.code !== 0) {
      this.failed(noSnapshot(r) ? NO_SNAPSHOT : m.said(r));
      return;
    }
    let held = snapshots.get(this);
    if (held?.text !== r.stdout) snapshots.set(this, (held = { text: r.stdout, data: JSON.parse(r.stdout) }));
    this.loaded = true;
    this.graphsError = "";
    this.setItems(graph, { items: held.data.needs_you ?? [], at: this.host.now(), error: "" });
  }

  setItems(graph, next) {
    this.counts[graph] = next;
    // A question that is gone takes its pending confirm with it.
    const c = this.confirm;
    if (c?.graph === graph && (next.error || (next.items && !next.items.some((i) => i.id === c.item)))) this.confirm = null;
    this.changed();
  }

  async readInbox(graph, flags, gen) {
    const at = this.host.now();
    const stamp = this.stamp;
    let next;
    try {
      const r = await this.graphwatch(m.inboxArgs(graph, flags));
      next = r.code === 0 ? { items: JSON.parse(r.stdout), at, error: "" } : { ...this.counts[graph], at, error: m.said(r) };
    } catch (e) {
      next = { ...this.counts[graph], at, error: String(e?.message ?? e) };
    }
    if (gen !== this.gen || stamp !== this.stamp) return;
    this.setItems(graph, next);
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

  /** Where a command would go now: the endpoint as saved, and graphwatch's flags for it. */
  target() {
    const e = this.endpoint();
    const { flags, error } = this.flags();
    return { flags, error, name: e.name, key: JSON.stringify([e.id, e.base, e.keyFile, flags]) };
  }

  /** Lite may have stopped or moved since the last pass. */
  async probe() {
    this.lite = await probeLite(this.host, this.tools.liteHome);
  }

  /** A button press: nothing is sent until it is confirmed. */
  ask(item, button, values) {
    delete this.errors[item.id];
    this.message = "";
    this.confirm = null;
    this.chosen = true;
    try {
      const to = this.target();
      if (to.error) throw new Error(to.error);
      if (this.stale(this.selected)) throw new Error(STALE);
      const plan = m.answerPlan(this.selected, item, button, values);
      const graph = this.graphs.find((g) => g.id === this.selected);
      const where = `Plan “${graph ? m.planName(graph, this.graphs) : this.selected}” on ${to.name}.`;
      this.confirm = {
        args: plan.args, sentence: `${where} ${plan.sentence}`,
        item: item.id, graph: this.selected, gen: this.gen, target: to.key, at: this.host.now(),
      };
    } catch (e) {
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
    if (!c || this.answering || c.gen !== this.gen || this.stale(c.graph) || this.host.now() - c.at < CONFIRM_MS) return;
    this.answering = true;
    this.changed();
    try {
      await this.probe();
      // Cancelled, or gone, while Lite was asked.
      if (this.confirm === c && c.gen === this.gen) {
        const to = this.target();
        if (to.error || to.key !== c.target) throw new Error(to.error ? `${MOVED} ${to.error}` : MOVED);
        this.stamp++;
        const r = await this.graphwatch([...c.args, ...to.flags]).finally(() => this.stamp++);
        if (c.gen === this.gen) {
          if (r.code === 0) {
            this.message = r.stdout.trim().split("\n").slice(0, 3).join("\n");
            // Gone at once: the next read may be a long one, and it must not be answered again.
            const held = this.counts[c.graph];
            if (held?.items) this.counts[c.graph] = { ...held, items: held.items.filter((i) => i.id !== c.item) };
          } else this.errors[c.item] = m.said(r);
        }
      }
    } catch (e) {
      if (c.gen === this.gen) this.errors[c.item] = String(e?.message ?? e);
    }
    this.answering = false;
    if (this.confirm === c) this.confirm = null;
    this.changed();
    return this.tick();
  }

  /**
   * The command that opens the selected graph drawn natively, or { error }.
   * graphwatch is asked first, so that one which cannot draw it opens no tab.
   */
  async draw(spaces, panes = []) {
    const graph = this.graphs.find((g) => g.id === this.selected);
    if (!graph || !this.tools?.graphwatch) return null;
    const [gen, endpoint] = [this.gen, this.endpoint()];
    const r = await this.graphwatch(["help", "snapshot"]);
    if (gen !== this.gen || graph.id !== this.selected) return null;
    if (noSnapshot(r)) return { error: NO_SNAPSHOT };
    const name = m.planName(graph, this.graphs);
    const tab = this.host.openTabs?.()[m.tabKey({ endpoint: endpoint.id, base: endpoint.base, keyFile: endpoint.keyFile, graph: graph.id })];
    if (m.isGraphTab(tab, name, spaces, panes)) return { name: "tab.select", args: { id: tab } };
    const plan = m.graphPlan({ endpoint, graph: graph.id, name }, spaces);
    return plan ?? { error: NO_SPACE };
  }

  /** The command that opens the selected graph's live view, or { error }. */
  async watch(spaces) {
    const before = this.target();
    if (before.error || !this.selected || !this.tools?.graphwatch) return null;
    const graph = this.selected;
    await this.probe();
    const to = this.target();
    if (to.error || to.key !== before.key) {
      this.tick();
      return { error: MOVED };
    }
    return m.openPlan(m.watchArgv(this.tools.graphwatch, graph, to.flags), spaces);
  }
}
