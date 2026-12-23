// The panel's state and what changes it: reading, starting Lite, answering.
// The window is handed in as `host`, so this runs under `node --test` too.
//
// host: exec(cmd, args, opts), hc(args), readTextFile(path), health(port),
//       sleep(ms), now(), saved(), save(list), closed(), saveClosed(map),
//       openTabs(), pickFiles(options)

import * as m from "./model.js";
import * as runner from "./run.js";
import * as draft from "./draft.js";
import { locate, probeLite, startLite } from "./lite.js";

/** Confirm is not taken this soon after the question: a double click's second press. */
export const CONFIRM_MS = 500;

/** The longest the clock waits after a slow read before the next. */
export const MAX_WAIT_MS = 30000;

const STALE = "This could not be read just now, so nothing can be answered until it is.";

const MOVED = "Where this would go has changed (Lite moved, or the endpoint was edited). Nothing was sent; try again.";

export const NO_SNAPSHOT = "This graphwatch has no `snapshot` command, so it cannot draw a plan natively. Use Terminal view, or update graphwatch.";

const noSnapshot = (r) => /unknown command "snapshot"/.test(r.stderr);

/** How often the dispatcher of the plan on screen is asked after. */
export const RUN_MS = 8000;

export const RUN_ONLY_LITE = "Run is offered for Lite on this computer only. For this endpoint, start the dispatcher yourself: enforcer dispatch ";

const GONE = "The endpoint this tab was opened for has been removed or changed. Close the tab and open the graph from the panel again.";

// The snapshot each pinned panel read last, kept off its properties: the app
// copies what a view can reach before an update and gives up past 10,000 objects.
const snapshots = new WeakMap();
const timelines = new WeakMap(); // the timeline, for the views that draw it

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
    // A draft belongs to Lite on this computer, so it outlives a change of
    // endpoint, and the dialog being closed: only its id is kept.
    const kept = pin ? null : host.savedDraft?.();
    this.draft = kept?.id ? { id: kept.id, view: null, at: 0 } : null;
    this.draftBusy = ""; // "start", "status", "refine", "accept" or "cancel"
    this.draftError = "";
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
    this.runs = {}; // graph id -> { server, lines, stopping, at }
    this.runAsk = null; // the question before workers are started
    this.epochAsk = null; // the question before a new epoch is started
    this.wantsStep = ""; // the step whose details are on screen
    this.step = null; // { graph, id, node, runs, error }
    this.runError = "";
    this.runBusy = "";
    this.importError = "";
    this.importing = false;
    this.drawing = { epoch: 0, all: false, opened: [] }; // what the graph tab asks to see
    snapshots.delete(this);
    timelines.delete(this);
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

  /** The pinned graph's last timeline as { data, text, error }, or null. */
  timeline() {
    return timelines.get(this) ?? null;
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
    this.runAsk = null;
    this.epochAsk = null;
    this.wantsStep = "";
    this.step = null;
    this.runError = "";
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
    return this.host.exec(...m.command(this.tools.graphwatch, args), { timeout: 30000 });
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
      if (this.pin) {
        await this.readSnapshot(this.pin.graph, flags, gen);
        // The tab offers Run and Stop too, so it asks after its plan's dispatcher.
        if (gen === this.gen && !this.runBlocker()) {
          await this.readSlug(flags, gen);
          if (gen === this.gen) await this.readRun(this.pin.graph, gen);
        }
        if (gen === this.gen) await this.readStep(this.pin.graph, flags, gen);
        return;
      }
      const r = await this.graphwatch(m.graphsArgs(flags));
      if (gen !== this.gen) return;
      if (r.code !== 0) {
        this.failed(m.said(r, this.endpoint().base));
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
      if (this.selected) await this.readRun(this.selected, gen);
      if (this.selected && gen === this.gen) await this.readStep(this.selected, flags, gen);
    } catch (e) {
      if (gen === this.gen) this.failed(String(e?.message ?? e));
    }
  }

  /** The graph tab's read: the drawing and its needs-you list in one. */
  async readSnapshot(graph, flags, gen) {
    const stamp = this.stamp;
    const r = await this.graphwatch(m.snapshotArgs(graph, flags, this.drawing));
    if (gen !== this.gen || stamp !== this.stamp) return;
    if (r.code !== 0) {
      this.failed(noSnapshot(r) ? NO_SNAPSHOT : m.said(r, this.endpoint().base));
      return;
    }
    let held = snapshots.get(this);
    if (held?.text !== r.stdout) snapshots.set(this, (held = { text: r.stdout, data: JSON.parse(r.stdout) }));
    this.loaded = true;
    this.graphsError = "";
    // The name the tab was opened under may be old by now.
    const title = m.clean(held.data.graph?.title);
    if (title && this.graphs[0]) this.graphs[0].name = title;
    // An earlier epoch asks nothing, and brings its own timeline.
    this.setItems(graph, { items: held.data.history ? [] : held.data.needs_you ?? [], at: this.host.now(), error: "" });
    if (held.data.history) timelines.set(this, { text: r.stdout, data: held.data.timeline ?? null, error: "" });
    else if (this.wantsTimeline) await this.readTimeline(graph, flags, gen);
  }

  /** Read only while a view draws it. A failed read keeps the last one. */
  async readTimeline(graph, flags, gen) {
    const r = await this.graphwatch(m.timelineArgs(graph, flags));
    if (gen !== this.gen) return;
    const last = timelines.get(this);
    let next;
    try {
      if (r.code !== 0) throw new Error(m.said(r));
      next = last?.text === r.stdout && !last.error ? last : { text: r.stdout, data: JSON.parse(r.stdout), error: "" };
    } catch (e) {
      next = { text: last?.text ?? "", data: last?.data ?? null, error: String(e?.message ?? e) };
    }
    if (next !== last) {
      timelines.set(this, next);
      this.changed();
    }
  }

  /**
   * What the graph tab is to show: { epoch } (0: the current one), { all },
   * { open: ids of finished steps } or { fold: one of those ids }.
   */
  redrawAs({ epoch, all, open, fold }) {
    const d = this.drawing;
    if (epoch !== undefined && epoch !== d.epoch) {
      this.drawing = { epoch, all: d.all, opened: [] };
      timelines.delete(this);
      this.confirm = null;
      this.runAsk = null;
    } else if (all !== undefined) this.drawing = { ...d, all, opened: [] };
    else if (open?.length) this.drawing = { ...d, opened: [...d.opened, open] };
    else if (fold) this.drawing = { ...d, opened: d.opened.filter((ids) => !ids.includes(fold)) };
    else return Promise.resolve();
    this.stamp++; // what a read under way says is for the old choice
    this.changed();
    return this.tick();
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

  /** The details of the step on screen, `nodes show`. */
  async readStep(graph, flags, gen) {
    const id = this.wantsStep;
    if (!id) return;
    let next;
    try {
      const r = await this.graphwatch(m.showArgs(graph, id, flags));
      if (r.code !== 0) throw new Error(m.said(r));
      const { node, runs } = JSON.parse(r.stdout);
      next = { graph, id, node, runs: runs ?? [], where: this.runs[graph]?.worked?.[node?.key], error: "" };
    } catch (e) {
      next = { graph, id, node: null, runs: [], error: String(e?.message ?? e) };
    }
    if (gen !== this.gen || id !== this.wantsStep) return;
    if (JSON.stringify(next) === JSON.stringify(this.step)) return;
    this.step = next;
    this.changed();
  }

  /** Which step's details are wanted ("" none). */
  showStep(id) {
    // Finished steps drawn as one are no step: `nodes show` has nothing for them.
    if (id?.startsWith("group:")) id = "";
    if ((id ?? "") === this.wantsStep) return Promise.resolve();
    this.wantsStep = id ?? "";
    this.step = null;
    this.changed();
    return this.wantsStep ? this.tick() : Promise.resolve();
  }

  /** The pinned plan's slug: a dispatcher started in a terminal may be named by it. */
  async readSlug(flags, gen) {
    const graph = this.graphs[0];
    if (!graph || graph.slug) return;
    const r = await this.graphwatch(m.graphsArgs(flags));
    if (gen !== this.gen || r.code !== 0) return;
    graph.slug = m.parseGraphs(r.stdout).find((g) => g.id === graph.id)?.slug ?? "";
  }

  /**
   * The dispatcher of `graph` in `dispatch status`, under whichever name it was
   * started with, or null. `mine` says it works this Lite; only then is it ours.
   */
  liveDispatcher(stdout, graph) {
    const slug = this.graphs.find((g) => g.id === graph)?.slug;
    const base = `http://127.0.0.1:${this.lite.port}`;
    const live = [graph, slug].filter(Boolean).map(m.word)
      .map((name) => ({ name, server: runner.runningOn(stdout, name, base) }))
      .filter((d) => d.server)
      .map((d) => ({ ...d, mine: d.server === base }));
    return live.find((d) => d.mine) ?? live[0] ?? null;
  }

  /** Why this plan cannot be run from here, or "". */
  runBlocker() {
    if (this.endpoint().id !== "lite") return `${RUN_ONLY_LITE}${this.selected}`;
    if (!this.lite?.running) return "Run needs Graph Watch Lite to be running.";
    const found = this.tools?.enforcer;
    const need = `Run needs the Enforcer dispatcher, ${runner.MIN_ENFORCER} or newer (the Enforcer plugin, or npm install -g @instruxi-io/enforcer).`;
    if (!found) return need;
    return runner.enforcerFit(found.split(" ")[0]) ? "" : `${need} The newest here is ${found.split(" ")[0]}.`;
  }

  dispatcher(dir = "") {
    return {
      enforcer: this.tools.enforcer.slice(this.tools.enforcer.indexOf(" ") + 1),
      base: `http://127.0.0.1:${this.lite.port}`,
      keyFile: `${this.tools.liteHome}/token`,
      dir,
    };
  }

  async dispatch(words, { dir, script, timeout = 30000 } = {}) {
    return this.host.exec("sh", runner.dispatchArgs(this.dispatcher(dir), words, script), { timeout });
  }

  /** Whether a dispatcher works this plan, and what it says. Asked again every few seconds. */
  async readRun(graph, gen = this.gen, now = false) {
    if (this.runBlocker()) return;
    const held = this.runs[graph];
    if (!now && held && this.host.now() - held.at < RUN_MS) return;
    const mine = `http://127.0.0.1:${this.lite.port}`;
    try {
      const all = await this.dispatch(["status"]);
      if (gen !== this.gen) return;
      if (all.code !== 0) {
        this.runs[graph] = { server: "", lines: [], error: m.said(all), at: this.host.now() };
        return;
      }
      const live = this.liveDispatcher(all.stdout, graph);
      // One on another server is named, and nothing more is done with it.
      const server = live?.mine ? live.server : "";
      const other = live && !live.mine ? m.clean(live.server, 200) : "";
      const name = live?.mine ? live.name : held?.name ?? m.word(graph);
      let lines = [];
      // One that ran and ended is asked too: its last line says why.
      if (server === mine || (!server && held?.lines.length)) {
        const one = await this.dispatch(["status", name]);
        if (gen !== this.gen) return;
        lines = one.code === 0 ? runner.statusLines(one.stdout) : [m.said(one)];
      }
      const worked = await this.readWorked(graph);
      if (gen !== this.gen) return;
      this.runs[graph] = { server, other, name, lines, worked, stopping: Boolean(server && held?.stopping), at: this.host.now() };
    } catch (e) {
      this.runs[graph] = { server: held?.server ?? "", name: held?.name, lines: [], error: String(e?.message ?? e), at: this.host.now() };
    }
    this.changed();
  }

  /** Where this plan's steps were worked, from the dispatcher's log on this computer. */
  async readWorked(graph) {
    const slug = this.graphs.find((g) => g.id === graph)?.slug ?? "";
    const r = await this.host.exec("sh", ["-c", runner.WORKED, "sh", m.word(graph), slug && m.word(slug), String(this.lite.port)]);
    const home = this.tools.userHome;
    return Object.fromEntries(Object.entries(runner.parseWorked(r.stdout)).map(([key, w]) =>
      [key, { ...w, cwd: m.clean(home && w.cwd.startsWith(`${home}/`) ? `~${w.cwd.slice(home.length)}` : w.cwd, 300) }]));
  }

  /** The folder workers are given, or why there is none. There is no default. */
  folderOf(folder) {
    const home = this.tools?.userHome ?? "";
    let dir = String(folder ?? "").trim();
    if (!dir) return { dir: "", why: "Choose the folder that holds your repo checkouts. There is no default." };
    if (dir === "~" || dir.startsWith("~/")) dir = `${home}${dir.slice(1)}`;
    if (!dir.startsWith("/")) return { dir: "", why: "The folder to work in must be an absolute path (or start with ~/)." };
    return { dir, why: "" };
  }

  /** Make the confirmed folder, and its parents, where it is missing. */
  async makeFolder(dir) {
    const r = await this.host.exec("sh", ["-c", runner.MAKE, "sh", dir]);
    if (r.code === 0) return;
    const error = new Error(`Could not create the folder ${dir}: ${m.said(r)}`);
    error.folder = { suggest: await this.underHome(dir) };
    throw error;
  }

  /** "~/apps/x" for "/apps/x", where there is no /apps but the home folder has one; else "". */
  async underHome(dir) {
    const home = this.tools?.userHome ?? "";
    const top = dir.split("/")[1];
    if (!home || !top) return "";
    const r = await this.host.exec("sh", ["-c", runner.UNDER_HOME, "sh", `/${top}`, `${home}/${top}`]);
    return r.code === 0 ? `~${dir}` : "";
  }

  runQuestion(graph, workers, folder) {
    const { dir, why } = this.folderOf(folder);
    return {
      graph: m.word(graph.id), workers, dir, why,
      sentence: runner.runSentence({ plan: m.askedName(graph, this.graphs), workers, folder: dir }),
    };
  }

  /** A press of Run: nothing starts until it is confirmed. */
  askRun(workers, folder) {
    this.runError = "";
    this.runAsk = null;
    this.epochAsk = null;
    this.confirm = null;
    this.chosen = true;
    try {
      const why = this.runBlocker();
      if (why) throw new Error(why);
      const graph = this.graphs.find((g) => g.id === this.selected);
      if (!graph) return;
      this.runAsk = { ...this.runQuestion(graph, workers, folder), gen: this.gen, port: this.lite.port, at: this.host.now() };
    } catch (e) {
      this.runError = String(e?.message ?? e);
    }
    this.changed();
  }

  /** The workers or folder typed into the open question. */
  updateRun(workers, folder) {
    const c = this.runAsk;
    const graph = c && this.graphs.find((g) => g.id === c.graph);
    if (!graph || this.runBusy) return;
    const next = this.runQuestion(graph, workers, folder);
    if (next.sentence === c.sentence && next.why === c.why) return;
    Object.assign(c, next, { suggest: "" });
    this.runError = "";
    this.changed();
  }

  cancelRun() {
    if (this.runAsk?.suggest || this.epochAsk?.suggest) this.runError = "";
    this.runAsk = null;
    this.epochAsk = null;
    this.changed();
  }

  async startRun() {
    const c = this.runAsk;
    if (!c || this.runBusy || c.gen !== this.gen || this.host.now() - c.at < CONFIRM_MS) return;
    if (!c.dir) {
      this.runError = c.why;
      this.changed();
      return;
    }
    this.runError = "";
    c.suggest = "";
    this.runBusy = "start";
    this.changed();
    try {
      await this.probe();
      if (this.runAsk === c && c.gen === this.gen) {
        if (!this.lite.running || this.lite.port !== c.port) throw new Error(MOVED);
        // One may have been started elsewhere since the last look.
        const all = await this.dispatch(["status"]);
        if (all.code === 0 && this.liveDispatcher(all.stdout, c.graph)?.mine) {
          if (this.runs[c.graph]) this.runs[c.graph].at = 0;
          throw new Error("A dispatcher is already running for this plan.");
        }
        if (this.runAsk !== c || c.gen !== this.gen) throw new Error("");
        await this.makeFolder(c.dir);
        if (this.runAsk !== c || c.gen !== this.gen) throw new Error("");
        // The preflight comes first and can take a while; the dispatcher then runs on its own.
        const r = await this.dispatch(runner.startWords(c.graph, c.workers, c.dir), { dir: c.dir, timeout: 180000 });
        if (c.gen === this.gen) {
          if (r.code !== 0) {
            const text = `${r.stdout}\n${r.stderr}`.split("\n").filter((l) => l && !l.startsWith("ok "));
            this.runError = text.slice(-8).join("\n") || `exit ${r.code}`;
          } else this.runs[c.graph] = { server: `http://127.0.0.1:${c.port}`, lines: ["Starting…"], at: 0 };
        }
      }
    } catch (e) {
      if (c.gen === this.gen) this.runError = String(e?.message ?? e);
      // A folder that could not be made is put right in the dialog, so it stays open.
      if (e?.folder && this.runAsk === c && c.gen === this.gen) {
        c.suggest = e.folder.suggest;
        this.runBusy = "";
        this.changed();
        return;
      }
    }
    this.runBusy = "";
    if (this.runAsk === c) this.runAsk = null;
    this.changed();
    return this.tick();
  }

  /** Why a new epoch cannot be started from here, or "". */
  epochBlocker() {
    if (this.endpoint().id !== "lite") return "A new epoch is offered for Lite on this computer only.";
    if (!this.lite?.running) return "A new epoch needs Graph Watch Lite to be running.";
    return this.tools?.gwlite ? "" : "A new epoch needs gwlite, which was not found.";
  }

  /** A live dispatcher counts the last epoch's attempts against the new one, so it is stopped first. */
  async noDispatcher(graph) {
    if (this.runBlocker()) return;
    const all = await this.dispatch(["status"]);
    if (all.code === 0 && this.liveDispatcher(all.stdout, graph)?.mine) {
      if (this.runs[graph]) this.runs[graph].at = 0;
      throw new Error("A dispatcher is running for this plan. Stop it first: it would carry this epoch's attempt counts into the next.");
    }
  }

  async reset(graph, ...more) {
    const r = await this.host.exec(this.tools.gwlite, ["reset", m.word(graph), "--json", ...more, "--home", this.tools.liteHome], { timeout: 30000 });
    if (r.code !== 0) throw new Error(m.said(r).replace(/^gwlite reset: /, ""));
    return JSON.parse(r.stdout);
  }

  /** A press of New epoch: the preview is read, and nothing changes until it is confirmed. */
  async askEpoch() {
    const graph = this.selected;
    if (this.runBusy || !graph) return;
    this.runError = "";
    this.runAsk = null;
    this.epochAsk = null;
    this.confirm = null;
    this.chosen = true;
    const gen = this.gen;
    this.runBusy = "preview";
    this.changed();
    try {
      const why = this.epochBlocker();
      if (why) throw new Error(why);
      await this.noDispatcher(graph);
      const p = await this.reset(graph);
      const would = p.would ?? {};
      if (would.needs_force) throw new Error("Work is still running in this epoch. Let it finish (or cancel it) before starting a new one.");
      if (gen === this.gen && graph === this.selected) {
        const name = m.askedName(this.graphs.find((g) => g.id === graph), this.graphs);
        this.epochAsk = {
          graph, gen, epoch: Number(p.epoch), at: this.host.now(), why: "",
          sentence: `Start epoch ${would.epoch} of ${name}? ${would.nodes_reset} steps go back to unrun. Epoch ${p.epoch} and its runs stay as history.`,
          lost: (would.lost ?? []).map((l) => `${m.clean(l.key)}: ${m.clean(l.detail, 200)}`),
        };
      }
    } catch (e) {
      if (gen === this.gen) this.runError = String(e?.message ?? e);
    }
    this.runBusy = "";
    this.changed();
  }

  /** The confirm of New epoch; with `run`, workers are started on it straight after. */
  async startEpoch({ run = false, workers = 1, folder = "" } = {}) {
    const c = this.epochAsk;
    if (!c || this.runBusy || c.gen !== this.gen || this.host.now() - c.at < CONFIRM_MS) return;
    if (run) {
      // Checked before the reset: an epoch is not started for a run that cannot follow.
      const why = this.runBlocker() || this.folderOf(folder).why;
      if (why) {
        c.why = why;
        this.changed();
        return;
      }
    }
    this.runBusy = "epoch";
    this.runError = "";
    c.suggest = "";
    this.changed();
    let started = false;
    try {
      await this.probe();
      await this.noDispatcher(c.graph);
      if (run) await this.makeFolder(this.folderOf(folder).dir);
      if (this.epochAsk !== c || c.gen !== this.gen) throw new Error("");
      await this.reset(c.graph, "--confirm-epoch", String(c.epoch));
      started = true;
    } catch (e) {
      if (c.gen === this.gen) this.runError = String(e?.message ?? e);
      if (e?.folder && this.epochAsk === c && c.gen === this.gen) {
        c.suggest = e.folder.suggest;
        this.runBusy = "";
        this.changed();
        return;
      }
    }
    this.runBusy = "";
    if (this.epochAsk === c) this.epochAsk = null;
    if (!started || c.gen !== this.gen) {
      this.changed();
      return;
    }
    delete this.runs[c.graph];
    this.drawing = { epoch: 0, all: this.drawing.all, opened: [] };
    this.stamp++;
    this.message = `Epoch ${c.epoch + 1} started: every step is unrun again.`;
    const graph = this.graphs.find((g) => g.id === c.graph);
    if (run && graph && this.selected === c.graph) {
      // Already confirmed, with the cost said, so it is not asked twice.
      this.runAsk = { ...this.runQuestion(graph, workers, folder), gen: this.gen, port: this.lite.port, at: this.host.now() - CONFIRM_MS };
      return this.startRun();
    }
    this.changed();
    return this.tick();
  }

  /** No new workers start; the running ones finish their step. */
  async stopRun() {
    const graph = this.selected;
    const run = this.runs[graph];
    if (!run?.server || this.runBusy || this.runBlocker()) return;
    this.runBusy = "stop";
    this.runError = "";
    this.changed();
    try {
      const r = await this.dispatch([run.name ?? m.word(graph)], { script: runner.STOP });
      if (r.code !== 0) this.runError = m.said(r);
      else run.stopping = true;
      run.at = 0;
    } catch (e) {
      this.runError = String(e?.message ?? e);
    }
    this.runBusy = "";
    this.changed();
  }

  /** Files a plan document into Lite and selects it. */
  async importPlan(path) {
    if (this.importing) return false;
    this.importError = "";
    this.importing = true;
    this.changed();
    const gen = this.gen;
    let done = false;
    try {
      let file = String(path ?? "").trim();
      if (file.startsWith("~/")) file = `${this.tools?.userHome}/${file.slice(2)}`;
      if (this.endpoint().id !== "lite") throw new Error("New plan files into Lite on this computer only.");
      if (!this.tools?.gwlite) throw new Error("gwlite was not found, so no plan can be filed.");
      if (!file.startsWith("/")) throw new Error("Give the plan file's absolute path (or start with ~/).");
      await this.probe();
      if (!this.lite.running) throw new Error(this.lite.reason);
      const r = await this.host.exec(this.tools.gwlite, ["import", file, "--home", this.tools.liteHome], { timeout: 30000 });
      if (r.code !== 0) throw new Error(m.said(r).replace(/^gwlite import: /, ""));
      if (gen === this.gen) {
        this.selected = runner.importedId(r.stdout) || this.selected;
        this.chosen = true;
        this.confirm = null;
        this.runAsk = null;
        this.message = r.stdout.trim().replace(/ hash \w+$/, "");
        done = true;
      }
    } catch (e) {
      if (gen === this.gen) this.importError = String(e?.message ?? e);
    }
    this.importing = false;
    this.changed();
    if (done) await this.tick();
    return done;
  }

  /** Why a plan cannot be drafted from a description here, or "". */
  draftBlocker() {
    if (this.endpoint().id !== "lite") return draft.ONLY_LITE;
    if (!this.tools?.gwlite) return "gwlite was not found, so no plan can be drafted.";
    if (!this.lite?.running) return this.lite?.reason ?? "Looking for Graph Watch Lite…";
    return "";
  }

  /** One `gwlite plan` command at a time; a second press while one runs does nothing. */
  async planCommand(kind, words, done) {
    if (this.draftBusy) return false;
    this.draftBusy = kind;
    if (kind !== "status") this.draftError = "";
    this.changed();
    let ok = false;
    try {
      const why = this.draftBlocker();
      if (why) throw new Error(why);
      const r = await this.host.exec(this.tools.gwlite, draft.planArgs(this.tools.liteHome, ...words), { timeout: 60000 });
      if (r.code !== 0) throw new Error(draft.planError(r));
      done(draft.parseDraft(r.stdout));
      ok = true;
    } catch (e) {
      this.draftError = String(e?.message ?? e);
      // A kept id that names no draft any more is let go.
      if (kind === "status" && /not a plan draft|not found/i.test(this.draftError)) this.dropDraft();
    }
    this.draftBusy = "";
    this.changed();
    return ok;
  }

  keepDraft(view) {
    this.draft = { id: view.id, view, at: this.host.now() };
    this.host.saveDraft?.({ id: view.id });
  }

  dropDraft() {
    this.draft = null;
    this.host.saveDraft?.(null);
  }

  /** Starts the planner, which calls a model: only a press of the button does. */
  async planStart(prompt) {
    const text = String(prompt ?? "").trim();
    if (this.draft) return false;
    if (!text) {
      this.draftError = "Describe the plan first.";
      this.changed();
      return false;
    }
    await this.probe();
    return this.planCommand("start", ["start", "--", text], (v) => this.keepDraft(v));
  }

  /** Looks at a draft that is being planned, or one kept from before. */
  async planPoll() {
    const d = this.draft;
    if (!d || this.draftBusy || this.draftBlocker()) return;
    if (d.view && !draft.working(d.view)) return;
    if (this.host.now() - d.at < draft.POLL_DRAFT_MS) return;
    d.at = this.host.now();
    await this.planCommand("status", ["status", d.id], (v) => {
      this.draftError = "";
      if (this.draft === d) this.keepDraft(v);
    });
  }

  async planRefine(text) {
    const words = String(text ?? "").trim();
    const d = this.draft;
    if (!d?.view || draft.working(d.view) || !words) return false;
    return this.planCommand("refine", ["refine", "--", d.id, words], (v) => this.keepDraft(v));
  }

  /** Saves the draft as a graph, and selects it. */
  async planAccept(folder) {
    const d = this.draft;
    if (d?.view?.state !== "ready") return false;
    const gen = this.gen;
    const where = String(folder ?? "").trim();
    let saved = null;
    await this.planCommand("accept", ["accept", ...(where ? ["--folder", where] : []), d.id], (v) => {
      saved = v;
      this.dropDraft();
    });
    if (!saved) return false;
    if (gen === this.gen && saved.graph_id) {
      this.selected = saved.graph_id;
      this.chosen = true;
      this.confirm = null;
      this.runAsk = null;
      this.message = `Saved “${saved.name}”. Nothing is run until you run it.`;
    }
    await this.tick();
    return true;
  }

  /** Stops the planner and gives the draft up. A draft that cannot be told so is let go all the same. */
  async planCancel() {
    const d = this.draft;
    if (!d || this.draftBusy) return false;
    const over = ["failed", "cancelled"].includes(d.view?.state);
    const ok = await this.planCommand("cancel", ["cancel", d.id], () => this.dropDraft());
    if (!ok && (over || !d.view)) {
      this.dropDraft();
      this.draftError = "";
      this.changed();
    }
    return !this.draft;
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
      const where = `Plan ${graph ? m.askedName(graph, this.graphs) : m.clean(this.selected)} on ${m.clean(to.name)}.`;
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
    // With no space on this computer the caller makes one and asks again.
    return plan ?? { needsSpace: true };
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
