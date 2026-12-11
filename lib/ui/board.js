import { spawn, spawnSync } from "node:child_process";
import { statSync, watch } from "node:fs";
import { homedir } from "node:os";
import { CONFIG, CONFIG_FILE, DEMO, ENV_FILE, HAS_CONFIG, SETUP, WATCH, WATCH_SECS, args } from "../config.js";
import { cache, collect, loadDemo, rebuild, titleOf } from "../model.js";
import { STATE_DIR, dropLock, lockHolder, readShared, takeLock, writeShared } from "../shared-cache.js";
import { REX_BIN, loadAgents, osc, statusReports, watchAgents } from "../sources/rex.js";
import { agentModel, agentsView } from "./agents.js";
import { kittyDelete, kittyImage } from "./canvas.js";
import { setupScreen } from "./setup.js";
import { BUCKET, graphView, progressRow } from "./graph.js";
import { BOXES, CARD_H, COLUMNS, DETAIL_H, S, TONE_STYLE, agentRow, cardText, fit, frameBottom, frameRaw, frameRow, frameTop, len, prRow, shortAgo, spread, worktreeRow } from "./term.js";
import { run } from "../util.js";

const VIEWS = [
  { key: "agents", label: "Agents" },
  { key: "board", label: "Board" },
  { key: "graph", label: "Dependencies" },
  { key: "setup", label: "Setup" },
];

const mtimes = () => [CONFIG_FILE, ENV_FILE].map((f) => statSync(f, { throwIfNoEntry: false })?.mtimeMs ?? 0).join();

export async function board() {
  const out = process.stdout;
  const interval = (WATCH ? WATCH_SECS : Number(CONFIG.refresh) || 30) * 1000;
  const state = {
    data: null,
    refreshing: false,
    othersRefreshing: false,
    selKey: null,
    scroll: [],
    hits: [],
    flash: null,
    lastClick: 0,
    view: SETUP || (!HAS_CONFIG && !DEMO) ? "setup" : VIEWS.some((v) => v.key === CONFIG.view) ? CONFIG.view : "agents",
    agentKey: null,
    showIdle: false,
    query: "",
    typing: false,
    agentScroll: 0,
    epicKey: null,
    nodeKey: null,
  };
  const gfx = {
    ok: false,
    cw: 0,
    ch: 0,
    colors: {
      1: [205, 49, 49],
      2: [13, 188, 121],
      3: [229, 229, 16],
      4: [36, 114, 200],
      5: [188, 63, 188],
      6: [17, 168, 205],
      8: [102, 102, 102],
      fg: [204, 204, 204],
      bg: [30, 30, 30],
    },
    shown: new Map(),
    get on() {
      return this.ok && this.cw > 0 && this.ch > 0;
    },
    get sig() {
      return `${this.cw}x${this.ch}:${JSON.stringify(this.colors)}`;
    },
  };
  let rexSession = null;
  try {
    rexSession = JSON.parse((await run(REX_BIN, ["whoami", "--json"], { timeout: 5000 })).stdout).session_id ?? null;
  } catch {}

  const itemsOf = (d) =>
    d
      ? [
          ...d.tickets.map((t) => ({ kind: "ticket", key: t.key, tone: t.tone, t })),
          ...d.reviewRequests.map((r) => ({ kind: "review", key: `review:${r.url}`, tone: "review", r })),
        ]
      : [];
  const { allAgents, matches, mentionsPR, recent, prEntries, agentItems, agentList } = agentModel(state);
  const items = () => itemsOf(state.data);
  const groups = () => COLUMNS.map((col) => items().filter((it) => col.tones.includes(it.tone)));
  const ticketByKey = (k) => state.data?.tickets.find((t) => t.key === k);
  const epics = () => (state.data?.epics ?? []).filter((e) => e.children.length);
  const currentEpic = () => epics().find((e) => e.key === state.epicKey) ?? epics()[0];
  const selected = () => {
    if (state.view === "setup") return null;
    if (state.view === "agents") {
      const list = agentList();
      return list.find((it) => it.key === state.agentKey) ?? (list[0] && ((state.agentKey = list[0].key), list[0]));
    }
    if (state.view === "graph") {
      const t = ticketByKey(state.nodeKey);
      if (t) return { kind: "ticket", key: t.key, tone: t.tone, t };
      const node = currentEpic()?.children.find((c) => c.key === state.nodeKey);
      return node ? { kind: "node", key: node.key, node } : null;
    }
    return items().find((it) => it.key === state.selKey);
  };
  const position = () => {
    const g = groups();
    for (let c = 0; c < g.length; c++) {
      const i = g[c].findIndex((t) => t.key === state.selKey);
      if (i >= 0) return { g, c, i };
    }
    const c = g.findIndex((list) => list.length);
    if (c >= 0) state.selKey = g[c][0].key;
    return { g, c: Math.max(c, 0), i: 0 };
  };

  const color = (n) => gfx.colors[n] ?? gfx.colors.fg;
  const withAlpha = (rgb, a) => [rgb[0], rgb[1], rgb[2], a];
  const bucketColor = (bucket) => (bucket === "todo" ? gfx.colors.fg : color(BUCKET[bucket].palette));

  const view = { state, gfx, epics, currentEpic, ticketByKey, withAlpha, bucketColor, agentItems, prEntries, mentionsPR };
  const setup = setupScreen(view);

  function render() {
    const W = out.columns || 120;
    const H = out.rows || 40;
    const detailH = DETAIL_H;
    const lines = [];
    const images = [];
    state.hits = [];
    if (W < 70 || H < 24) {
      for (let y = 0; y < H; y++) lines.push(y === Math.floor(H / 2) ? fit([["  Make the pane bigger to see the board", S.muted]], W) : " ".repeat(W));
      return { lines, images };
    }
    const data = state.data;
    const all = items();
    const count = (tones) => all.filter((it) => tones.includes(it.tone)).length;

    const chips = [];
    const chip = (n, label, style) => n && chips.push([`${label.replace("#", n)}`, style], ["     ", null]);
    const agentGroups = agentItems();
    const agentsIn = (title) => agentGroups.find((x) => x.g.title === title)?.items.length ?? 0;
    if (state.view === "setup") {
      chips.push(...setup.chips());
    } else if (state.view === "agents") {
      chip(agentsIn("NEEDS YOU"), "◆ # need you", S.bYellow);
      chip(agentsIn("ERROR"), "✗ # error", S.bRed);
      chip(agentsIn("WORKING"), "◐ # working", S.bBlue);
      chip(agentsIn("YOUR OPEN PRS"), "⎇ # open PRs", S.bGreen);
      chip(agentsIn("FINISHED"), "● # finished", S.bGreen);
      chip(agentsIn("IDLE"), "○ # idle", S.muted);
      if (data && !chips.length && !state.query) chips.push(["No agents running in Rex.", S.muted], ["     ", null]);
      if (state.typing || state.query) {
        chips.length = 0;
        const n = agentList().length;
        chips.push(["/ ", S.bCyan], [state.query, S.bold], [state.typing ? "▏" : "", S.cyan],
          [`    ${n} match${n === 1 ? "" : "es"}`, S.muted],
          [state.typing ? "    ⏎ done   esc clear" : "    / edit   esc clear", S.muted]);
      } else chips.push(["/ search", S.muted]);
    } else {
    chip(agentsIn("NEEDS YOU"), agentsIn("NEEDS YOU") === 1 ? "◆ # agent needs you" : "◆ # agents need you", S.bYellow);
    chip(count(["you"]), "◆ # need you", S.bYellow);
    chip(count(["broken"]), "✗ # broken", S.bRed);
    chip(count(["ready"]), "✓ # ready to merge", S.bGreen);
    chip(count(["busy"]), "◐ # in progress", S.bBlue);
    chip(count(["waiting"]), "◌ # waiting", S.bMagenta);
    chip(count(["review"]), "◉ # to review", S.bCyan);
    if (data && !chips.length) chips.push(["All clear. Nothing needs you right now.", S.green]);
    }
    if (!data && state.view !== "setup") chips.push(["Loading tickets, PRs and agents…", S.muted]);
    const stamp =
      state.refreshing || state.othersRefreshing
        ? [["◐ refreshing", S.blue]]
        : state.flash && Date.now() < state.flash.until
          ? [[state.flash.text, state.flash.style]]
          : data
            ? [[`updated ${new Date(data.at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}`, S.muted]]
            : [];
    const tabs = VIEWS.flatMap((v, i) => [
      ["   ", null],
      [`${i + 1} `, S.muted],
      [v.label, v.key === state.view ? S.bCyan : S.muted],
    ]);
    lines.push(frameTop(W, BOXES.round, S.muted, [["Nest", S.bold], ...tabs], stamp));
    lines.push(frameRow(W, BOXES.round, S.muted, chips));
    epics().slice(0, 2).forEach((e, i) => lines.push(progressRow(view, e, W, lines.length, images, i)));
    lines.push(frameBottom(W, BOXES.round, S.muted));

    lines.push(data?.errors.length && state.view !== "setup" ? fit([[` ! ${data.errors.join("   ")}`, S.red]], W) : " ".repeat(W));

    const areaTop = lines.length;
    if (state.view === "setup") {
      lines.push(...setup.render(W, areaTop, H - areaTop - detailH));
    } else if (state.view === "graph") {
      const areaH = H - areaTop - detailH;
      lines.push(...graphView(view, W, areaTop, areaH, images));
    } else if (state.view === "agents") {
      lines.push(...agentsView(view, W, areaTop, H - areaTop - detailH));
    } else {
      const gap = 1;
      const cw = Math.floor((W - 2 - gap * (COLUMNS.length - 1)) / COLUMNS.length);
      const left = " ".repeat(Math.max(1, Math.floor((W - (cw * COLUMNS.length + gap * (COLUMNS.length - 1))) / 2)));
      const { g, c: selC } = position();
      lines.push(left + COLUMNS.map((col, i) => fit([[`● ${col.title} `, col.style], [String(g[i].length), S.muted]], cw)).join(" ".repeat(gap)));

      const cardsTop = lines.length;
      const areaH = H - cardsTop - detailH;
      const fits = Math.max(1, Math.floor(areaH / CARD_H));
      const columnsRows = COLUMNS.map((_, ci) => {
        const list = g[ci];
        const rows = [];
        if (!list.length) {
          rows.push(" ".repeat(cw), fit([["  nothing here", S.muted]], cw));
          while (rows.length < areaH) rows.push(" ".repeat(cw));
          return rows;
        }
        const selI = ci === selC ? Math.max(0, list.findIndex((t) => t.key === state.selKey)) : -1;
        let scroll = Math.min(state.scroll[ci] ?? 0, Math.max(0, list.length - fits));
        if (selI >= 0 && selI < scroll) scroll = selI;
        if (selI >= scroll + fits) scroll = selI - fits + 1;
        state.scroll[ci] = scroll;
        const shown = list.slice(scroll, scroll + fits);
        const x = len(left) + ci * (cw + gap);
        shown.forEach((it) => {
          const isSel = it.key === state.selKey;
          const [tone, toneBold] = TONE_STYLE[it.tone];
          const box = isSel ? BOXES.heavy : BOXES.round;
          const border = isSel ? toneBold : S.muted;
          const y = cardsTop + rows.length;
          state.hits.push({ key: it.key, x0: x, x1: x + cw - 1, y0: y, y1: y + CARD_H - 1 });
          const [head, age, title, foot] = cardText(it);
          rows.push(frameTop(cw, box, border));
          rows.push(frameRaw(box, border, spread([[head, toneBold]], [[age, S.muted]], cw - 4)));
          rows.push(frameRow(cw, box, border, [[title || "—", S.text]]));
          rows.push(frameRow(cw, box, border, [[foot, tone]]));
          rows.push(frameBottom(cw, box, border));
        });
        const hiddenAbove = scroll;
        const hiddenBelow = list.length - scroll - shown.length;
        if (hiddenAbove || hiddenBelow) {
          const parts = [hiddenAbove && `↑ ${hiddenAbove}`, hiddenBelow && `↓ ${hiddenBelow} more`].filter(Boolean).join("   ");
          if (rows.length < areaH) rows.push(fit([[`  ${parts}`, S.muted]], cw));
        }
        while (rows.length < areaH) rows.push(" ".repeat(cw));
        return rows.slice(0, areaH);
      });
      for (let y = 0; y < areaH; y++) {
        const row = left + columnsRows.map((r) => r[y]).join(" ".repeat(gap));
        lines.push(row + " ".repeat(Math.max(0, W - len(left) - cw * COLUMNS.length - gap * (COLUMNS.length - 1))));
      }
    }

    const sel = selected();
    const hint = (pairs) => pairs.flatMap(([k, label], i) => [[k, S.bold], [` ${label}${i < pairs.length - 1 ? "   " : ""}`, S.muted]]);
    const common = [[`1-${VIEWS.length}`, "views"], ["r", "refresh"], ["esc", "hide"], ["q", "quit"]];
    const inner = detailH - 2;
    const panelLines = [];
    const panel = (border, title, right, body, keys) => {
      const shown = body.length > inner ? [...body.slice(0, inner - 1), [[`… ${body.length - inner + 1} more`, S.muted]]] : body;
      panelLines.push(frameTop(W, BOXES.round, border, title, right));
      for (let k = 0; k < inner; k++) panelLines.push(frameRow(W, BOXES.round, border, shown[k] ?? []));
      panelLines.push(frameBottom(W, BOXES.round, border, hint(keys)));
    };
    if (state.view === "setup") {
      const p = setup.panel(W);
      panel(S.bCyan, p.title, [], p.body, [...p.keys, [`1-${VIEWS.length}`, "views"], ["esc", "hide"], ["q", "quit"]]);
    } else if (!sel) {
      panel(S.muted, [[data ? "Nothing on the board" : "Loading", S.bold]], [],
        data ? [[], [["Start an agent, open a PR or create a worktree, or run rex-nest --all to see stale tickets.", S.muted]]] : [], common);
    } else if (sel.kind === "node") {
      const n = sel.node;
      const b = BUCKET[n.bucket];
      const kids = currentEpic()?.children ?? [];
      const statusOf = (k) => kids.find((c) => c.key === k)?.status ?? "?";
      const body = [[["→ ", b.style], [`${n.status}`, b.bold], ["   not on the board: no PR, worktree or agent", S.muted]], []];
      for (const k of n.blockedBy) body.push([["⇠ ", S.yellow], [`after ${k} `, S.text], [`(${statusOf(k)})`, S.muted]]);
      for (const c of kids.filter((c) => c.blockedBy.includes(n.key))) body.push([["⇢ ", S.muted], [`blocks ${c.key} `, S.text], [`(${c.status})`, S.muted]]);
      if (body.length === 2) body.push([["No blocking links to other tickets in this epic.", S.muted]]);
      panel(b.bold, [[n.key, b.bold], ["  ", null], [n.title, S.bold]], [[n.status, b.style]], body, [["⏎", `open in ${trackerName()}`], ["e", "next epic"], ...common]);
    } else if (sel.kind === "ticket") {
      const t = sel.t;
      const [tone, toneBold] = TONE_STYLE[t.tone];
      const status = t.issue?.status ? [[t.issue.status, t.issue.category === "done" ? S.green : t.issue.category === "doing" ? S.blue : S.muted]] : [];
      const body = [[["→ ", tone], [t.next, toneBold]]];
      for (const b of t.issue?.blockedBy ?? []) body.push([["⇢ ", S.yellow], [`blocked by ${b.key} `, S.text], [`(${b.status})`, S.muted]]);
      body.push([]);
      const repoW = Math.min(24, Math.max(8, ...t.prs.map((p) => len(p.repo))));
      for (const p of t.prs) body.push(prRow(p, repoW));
      for (const w of t.worktrees.filter((w) => !t.prs.some((p) => p.repo === w.repo && p.head === w.branch))) body.push(worktreeRow(w));
      for (const a of t.agents) body.push(agentRow(a));
      if (body.length === 2) body.push([["No PRs, worktrees or agents for this ticket.", S.muted]]);
      panel(toneBold, [[t.key, toneBold], ["  ", null], [titleOf(t), S.bold]], status, body,
        [["⏎", "actions"], ["o", "PR"], ["a", "agent"], ["w", "worktree"], ["i", trackerName()], ...(state.view === "graph" ? [["e", "next epic"]] : []), ...common]);
    } else if (sel.kind === "review") {
      const r = sel.r;
      const ciSeg =
        r.ci === "SUCCESS" ? ["✓ checks", S.green]
        : r.ci === "FAILURE" || r.ci === "ERROR" ? ["✗ checks", S.red]
        : r.ci === "PENDING" || r.ci === "EXPECTED" ? ["◌ checks", S.yellow]
        : ["· no checks", S.muted];
      const reviewSeg =
        r.review === "APPROVED" ? ["✓ approved by someone else", S.green]
        : r.review === "CHANGES_REQUESTED" ? ["✗ changes requested", S.red]
        : ["◌ waiting for review", S.muted];
      panel(S.bCyan, [[`${r.repo} #${r.number}`, S.bCyan], ["  ", null], [r.title, S.bold]], [[`@${r.author ?? "?"}`, S.muted]], [
        [["→ ", S.cyan], [`Review requested by @${r.author ?? "?"}`, S.bCyan], [`   opened ${shortAgo(r.createdAt)} ago`, S.muted]],
        [],
        [["⎇ ", S.muted], [r.draft ? "draft   " : "open   ", r.draft ? S.muted : S.text], [`${ciSeg[0]}   `, ciSeg[1]], [reviewSeg[0], reviewSeg[1]]],
        [["± ", S.muted], [`+${r.additions}`, S.green], [" ", null], [`−${r.deletions}`, S.red], [`  in ${r.changedFiles ?? "?"} file${r.changedFiles === 1 ? "" : "s"}`, S.muted]],
        [["↗ ", S.muted], [r.url, S.muted]],
      ], [["⏎", "open PR"], ...common]);
    } else if (state.view === "agents") {
      const a = sel.a;
      const wrap = (text, style, first, max) => {
        const w = W - 4 - len(first);
        const rows = [];
        for (let i = 0; i < text.length && rows.length < max; i += w) rows.push([[rows.length ? " ".repeat(len(first)) : first, style], [text.slice(i, i + w), style]]);
        return rows;
      };
      const body = [];
      let title;
      let right;
      let border;
      let keys;
      if (sel.kind === "pr") {
        const { p, t } = sel;
        const [tone, toneBold] = TONE_STYLE[sel.tone];
        border = toneBold;
        title = [[t.key, toneBold], ["  ", null], [titleOf(t) || p.title, S.bold]];
        right = t.issue?.status ? [[`${trackerName()}: ${t.issue.status}`, S.muted]] : [];
        body.push([["→ ", tone], [t.next, toneBold]]);
        body.push(prRow(p, len(p.repo)));
        if (a) body.push([["◇ ", S.muted], ["from ", S.muted], [a.name, S.text], [`   ${a.place} · ${shortAgo(a.at)} ago`, S.muted],
          [sel.linked.length > 1 ? `   +${sel.linked.length - 1} other session${sel.linked.length > 2 ? "s" : ""} mention it` : "", S.muted]]);
        else body.push([["◇ No agent session mentions this PR.", S.muted]]);
        keys = [["⏎", a ? "go to agent" : "open PR"], ["o", "PR"], ["i", trackerName()]];
      } else {
        const g = sel.group;
        const [tone, toneBold] = TONE_STYLE[g?.tone ?? sel.tone];
        border = toneBold;
        title = [[a.name, toneBold]];
        right = [[`${a.place} · ${shortAgo(a.at)} ago`, S.muted]];
        body.push([["→ ", tone], [g?.title.toLowerCase().replace(/^./, (c) => c.toUpperCase()) ?? a.state, toneBold],
          [a.ticket ? `   ${a.ticket}` : "", S.text], [a.cwd ? `   ⌂ ${a.cwd.replace(homedir(), "~")}` : "", S.muted]]);
        for (const e of prEntries().filter((e) => mentionsPR(a, e.p))) body.push(prRow(e.p, len(e.p.repo)));
        keys = [["⏎", "go to agent"]];
      }
      if (a?.screen?.prompt) body.push(...wrap(a.screen.prompt, S.text, "❯ ", 1));
      if (a?.screen?.recap) body.push(...wrap(a.screen.recap, S.muted, "※ ", Math.max(1, DETAIL_H - 2 - body.length)));
      panel(border, title, right, body, [...keys, ["/", "search"], ...common]);
    } else {
      const a = sel.a;
      const [tone, toneBold] = TONE_STYLE[sel.tone];
      const what =
        sel.tone === "you" ? "The agent is waiting for you"
        : sel.tone === "busy" ? "The agent is working"
        : sel.tone === "broken" ? "The agent hit an error"
        : a.unread ? "The agent finished; you haven't looked yet"
        : "The agent is idle";
      const msg = a.message.replace(/^#+\s*/, "").replace(/\s+/g, " ");
      const wrapW = W - 8;
      const wrapped = [];
      for (let i = 0; i < msg.length && wrapped.length < 4; i += wrapW) wrapped.push([[msg.slice(i, i + wrapW), S.text]]);
      panel(toneBold, [[a.name, toneBold]], [[`Rex · ${a.place}`, S.muted]], [
        [["→ ", tone], [what, toneBold], [`   ${shortAgo(a.at)} ago`, S.muted]],
        ...(a.cwd ? [[["⌂ ", S.muted], [a.cwd.replace(homedir(), "~"), S.muted]]] : []),
        [],
        ...(wrapped.length ? wrapped : [[["No message yet.", S.muted]]]),
      ], [["⏎", "go to agent"], ...common]);
    }
    while (lines.length < H - detailH) lines.push(" ".repeat(W));
    return { lines: [...lines.slice(0, H - detailH), ...panelLines], images };
  }

  const draw = () => {
    const { lines, images } = render();
    let seq = "\x1b[?2026h";
    const size = `${out.columns}x${out.rows}`;
    if (state.size !== size) {
      state.size = size;
      seq += "\x1b_Ga=d,d=A,q=2\x1b\\";
      gfx.shown.clear();
    }
    const want = new Map(images.map((im) => [im.id, im]));
    for (const [id, sig] of gfx.shown) {
      if (want.get(id)?.sig !== sig) {
        seq += kittyDelete(id);
        gfx.shown.delete(id);
      }
    }
    seq += `\x1b[H${lines.join("\r\n")}`;
    for (const im of images) {
      if (gfx.shown.has(im.id)) continue;
      seq += kittyImage(im.id, im.col, im.row, im.cols, im.rows, im.z, im.paint());
      gfx.shown.set(im.id, im.sig);
    }
    out.write(`${seq}\x1b[?2026l`);
  };
  const flash = (text, style = S.yellow) => {
    state.flash = { text, style, until: Date.now() + 3000 };
    draw();
    setTimeout(draw, 3100);
  };
  const detached = (cmd, argv) => {
    try {
      const child = spawn(cmd === "rex" ? REX_BIN : cmd, argv, { detached: true, stdio: "ignore" });
      child.on("error", (e) => flash(`! ${cmd}: ${e.code || e.message}`, S.red));
      child.unref();
    } catch (e) {
      flash(`! ${cmd}: ${e.message}`, S.red);
    }
  };
  const trackerName = () => state.data?.tracker?.name ?? "issue";
  const openIssue = (url) => (url ? detached("open", [url]) : flash(state.data?.tracker ? `No ${trackerName()} link for this ticket` : "No issue tracker configured; set tracker in the config"));
  const rexDo = (action, params = {}) =>
    detached("rex", ["do", action, ...Object.entries({ ...params, session_id: rexSession }).filter(([, v]) => v != null).map(([k, v]) => `${k}=${v}`)]);

  const notify = (prev) => {
    if (!prev) return;
    const prevData = state.data;
    state.data = prev;
    const before = new Map([...itemsOf(prev), ...agentList()].map((it) => [it.key, it.tone]));
    state.data = prevData;
    const msgs = [];
    for (const it of [...items(), ...agentList()]) {
      const was = before.get(it.key);
      if (it.kind === "ticket" && ["you", "broken", "ready"].includes(it.tone) && was !== it.tone) msgs.push(`${it.t.key}: ${it.t.next}`);
      if (it.kind === "review" && !was) msgs.push(`Review requested: ${it.r.repo} #${it.r.number} ${it.r.title}`);
      if (it.kind === "agent" && it.tone === "you" && was !== "you") msgs.push(`Agent needs you: ${it.a.name}`);
    }
    for (const m of msgs.slice(0, 3)) out.write(`\x1b]9;${m.replace(/[\x00-\x1f\x7f;]/g, " ")}\x07`);
  };

  // Reports go out only when they change: each one is an event every board hears.
  let lastReport = null;
  const report = (data) => {
    if (DEMO) return;
    const seq = statusReports(data);
    if (seq !== lastReport) out.write(seq);
    lastReport = seq;
  };

  const apply = (data, mine) => {
    if (!data?.tickets || (state.data && data.at <= state.data.at)) return;
    // Data a board built under other settings, such as before a save, is ignored; this
    // board refreshes with its own.
    if (!DEMO && data.settings !== startedWith) return;
    const prev = state.data;
    state.data = data;
    report(data);
    if (mine) notify(prev);
    setup.onData();
    draw();
    // Agents changed after this data was collected: read them again.
    if (live.lastEvent > data.at) liveAgents();
  };

  // Agents, live: Rex announces every status change, and the board reads the
  // agents again and rebuilds its tickets from the GitHub and tracker data it
  // already has. Only the agents that changed get their screen read again.
  const live = { lastEvent: 0, changed: new Set(), timer: null, running: false, again: false };
  const liveAgents = async () => {
    if (!state.data?.raw) return;
    if (live.running) {
      live.again = true;
      return;
    }
    live.running = true;
    const changed = live.changed;
    live.changed = new Set();
    try {
      const base = state.data;
      const reuse = new Map(base.raw.agents.map((a) => [a.blockId, a.screen]));
      const agents = await loadAgents({ reuse, changed });
      if (state.data !== base && state.data.at !== base.at) {
        live.again = true;
      } else {
        const data = rebuild(state.data, agents);
        data.at = state.data.at;
        const prev = state.data;
        state.data = data;
        report(data);
        notify(prev);
        draw();
        cache(data);
      }
    } catch {}
    live.running = false;
    if (live.again) {
      live.again = false;
      liveAgents();
    }
  };
  const onAgentEvent = (blockId, kind) => {
    const known = state.data?.raw?.agents.some((a) => a.blockId === blockId);
    if (kind !== "status" && !known) return;
    live.lastEvent = Date.now();
    live.changed.add(blockId);
    clearTimeout(live.timer);
    live.timer = setTimeout(liveAgents, 300);
  };

  const refresh = async (force = false) => {
    if (DEMO) return force && flash("Demo data; nothing to refresh", S.blue);
    if (state.refreshing) return;
    if (!takeLock()) {
      if (force) flash("Another board is refreshing; this one updates when it's done", S.blue);
      return;
    }
    state.refreshing = true;
    draw();
    try {
      const data = await collect();
      data.at = Date.now();
      data.settings = startedWith;
      writeShared(data);
      apply(JSON.parse(JSON.stringify(data)), true);
      await cache(data);
    } catch (e) {
      flash(`! ${String(e.message || e).split("\n")[0]}`, S.red);
    } finally {
      dropLock();
      state.refreshing = false;
      draw();
    }
  };

  let stopWatching = () => {};
  const tick = () => {
    if (!DEMO && mtimes() !== startedWith && !setup.editing()) return restart();
    const shared = readShared();
    if (shared) apply(shared, false);
    const others = !state.refreshing && lockHolder() !== null;
    if (others !== state.othersRefreshing) {
      state.othersRefreshing = others;
      draw();
    }
    if (!state.data || Date.now() - state.data.at > interval) refresh();
    probe();
  };

  const moveBoard = (dc, di) => {
    const { g, c, i } = position();
    if (!g.some((l) => l.length)) return;
    if (dc) {
      let nc = c;
      do nc = (nc + dc + g.length) % g.length;
      while (!g[nc].length);
      state.selKey = g[nc][Math.min(i, g[nc].length - 1)].key;
    } else {
      const list = g[c];
      state.selKey = list[Math.max(0, Math.min(list.length - 1, i + di))].key;
    }
  };
  const moveGraph = (dx, dy) => {
    const nodes = state.graph?.nodes ?? [];
    const cur = nodes.find((n) => n.key === state.nodeKey);
    if (!cur) return;
    const centre = (n) => [n.x + n.w / 2, n.y + n.h / 2];
    const [cx, cy] = centre(cur);
    let best = null;
    for (const n of nodes) {
      if (n === cur) continue;
      const [nx, ny] = centre(n);
      const primary = dx ? (nx - cx) * dx : (ny - cy) * dy;
      if (primary <= 0) continue;
      const score = primary + 3 * Math.abs(dx ? ny - cy : nx - cx);
      if (!best || score < best.score) best = { n, score };
    }
    if (best) state.nodeKey = best.n.key;
  };
  const moveAgents = (dx, dy) => {
    const groups = agentItems().filter((g) => g.items.length);
    const list = groups.flatMap((g) => g.items);
    if (!list.length) return;
    const i = Math.max(0, list.findIndex((it) => it.key === state.agentKey));
    if (dy) state.agentKey = list[Math.max(0, Math.min(list.length - 1, i + dy))].key;
    else {
      const gi = groups.findIndex((g) => g.items.includes(list[i]));
      state.agentKey = groups[(gi + dx + groups.length) % groups.length].items[0].key;
    }
  };
  const move = (dx, dy) => {
    if (state.view === "agents") {
      moveAgents(dx, dy);
    }
    else if (state.view === "graph") moveGraph(dx, dy);
    else moveBoard(dx, dy);
    draw();
  };

  const setView = (view) => {
    if (view === state.view) return;
    if (view === "setup") setup.open();
    if (view === "graph") {
      if (!epics().length) return flash("No epic with child tickets among the active tickets");
      const t = ticketByKey(state.selKey);
      const epicKey = t?.issue?.isEpic ? t.key : t?.issue?.parent;
      if (epics().some((e) => e.key === epicKey)) state.epicKey = epicKey;
      state.nodeKey = currentEpic().children.some((c) => c.key === state.selKey) ? state.selKey : null;
    }
    if (state.view === "graph" && view === "board" && ticketByKey(state.nodeKey)) state.selKey = state.nodeKey;
    state.view = view;
    draw();
  };
  const toggleView = () => {
    if (state.view === "graph") return setView("board");
    if (!epics().length) return flash("No epic with child tickets among the active tickets");
    const t = ticketByKey(state.selKey);
    const epicKey = t?.issue?.isEpic ? t.key : t?.issue?.parent;
    if (epics().some((e) => e.key === epicKey)) state.epicKey = epicKey;
    state.nodeKey = currentEpic().children.some((c) => c.key === state.selKey) ? state.selKey : null;
    state.view = "graph";
    draw();
  };
  const nextEpic = () => {
    const list = epics();
    if (state.view !== "graph" || list.length < 2) return;
    state.epicKey = list[(list.indexOf(currentEpic()) + 1) % list.length].key;
    state.nodeKey = null;
    draw();
  };

  const act = (what) => {
    const sel = selected();
    if (!sel) return;
    if (sel.kind === "pr") {
      if (what === "pr" || (what === "menu" && !sel.a)) return detached("open", [sel.p.url]);
      if (what === "issue") return openIssue(sel.t.url);
      if (what === "menu" || what === "agent") {
        if (!sel.a) return flash("No agent session mentions this PR");
        return rexDo("rex_nest_agent", { target_session: sel.a.sessionId, window_id: sel.a.windowId, block_id: sel.a.blockId });
      }
      return;
    }
    if (sel.kind === "node") {
      if (what === "menu" || what === "issue") return openIssue(sel.node.url);
      return flash(`${sel.key} has no PR, worktree or agent`);
    }
    if (sel.kind === "review") {
      if (what === "menu" || what === "pr") return detached("open", [sel.r.url]);
      return flash("That key is for tickets");
    }
    if (sel.kind === "agent") {
      if (what === "menu" || what === "agent") return rexDo("rex_nest_agent", { target_session: sel.a.sessionId, window_id: sel.a.windowId, block_id: sel.a.blockId });
      return flash("That key is for tickets");
    }
    const t = sel.t;
    if (what === "menu") return rexDo("rex_nest_ticket", { key: t.key });
    if (what === "issue") return openIssue(t.url);
    if (what === "pr") {
      const prs = t.prs.filter((p) => p.state === "OPEN");
      const list = prs.length ? prs : t.prs;
      if (!list.length) return flash(`${t.key} has no PR yet`);
      if (list.length > 1) return rexDo("rex_nest_ticket", { key: t.key });
      return detached("open", [list[0].url]);
    }
    if (what === "agent") {
      if (!t.agents.length) return flash(`${t.key} has no agent`);
      const a = t.agents[0];
      return rexDo("rex_nest_agent", { target_session: a.sessionId, window_id: a.windowId, block_id: a.blockId });
    }
    if (what === "worktree") {
      if (!t.worktrees.length) return flash(`${t.key} has no worktree`);
      if (t.worktrees.length > 1) return rexDo("rex_nest_ticket", { key: t.key });
      return rexDo("rex_nest_worktree", { path: t.worktrees[0].path, repo: t.worktrees[0].repo });
    }
  };

  const probe = () => out.write("\x1b[16t\x1b[14t");
  // Settings are read once at startup, so a saved change restarts the board in place.
  const startedWith = mtimes();
  // In the Rex overlay, init.lua runs the board in a loop and starts it again when it exits
  // with REX_NEST_RESTART. Run by hand in a terminal there's no loop, so it starts a new
  // board itself and waits for it.
  const restart = () => {
    dropLock();
    process.stdin.removeAllListeners("data");
    process.stdin.setRawMode(false);
    process.stdin.pause();
    out.write("\x1b_Ga=d,d=A,q=2\x1b\\");
    const code = Number(process.env.REX_NEST_RESTART);
    if (code) process.exit(code);
    const child = spawnSync(process.execPath, [process.argv[1], "--board", ...args.filter((a) => !["--setup", "--board", "-b"].includes(a))], { stdio: "inherit" });
    process.exit(child.status ?? 0);
  };
  Object.assign(view, { draw, flash, restart });
  const quit = () => {
    stopWatching();
    dropLock();
    out.write(`${osc(["state=clear"])}\x1b_Ga=d,d=A,q=2\x1b\\\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?1049l`);
    process.exit(0);
  };

  const onKey = (k) => {
    if (k === "\x03") return quit();
    if (state.typing) {
      if (k === "\x1b") {
        state.typing = false;
        state.query = "";
      } else if (k === "\r" || k === "\n") state.typing = false;
      else if (k === "\x7f" || k === "\b") state.query = state.query.slice(0, -1);
      else if (k === "\x15") state.query = "";
      else if (k.startsWith("\x1b[")) return onNav(k);
      else if (k >= " ") state.query += k;
      state.agentKey = null;
      state.agentScroll = 0;
      return draw();
    }
    if (state.view === "setup" && setup.key(k)) return;
    if (k === "/") {
      if (state.view !== "agents") setView("agents");
      state.typing = true;
      return draw();
    }
    if (k === "\x1b" && state.query) {
      state.query = "";
      return draw();
    }
    if (k === "q") return quit();
    if (k === "\x1b") return rexDo("rex_nest_toggle");
    return onNav(k);
  };
  const onNav = (k) => {
    if (k === "\x1b[D" || k === "h" || k === "\x1b[Z") return move(-1, 0);
    if (k === "\x1b[C" || k === "l" || k === "\t") return move(1, 0);
    if (k === "\x1b[A" || k === "k") return move(0, -1);
    if (k === "\x1b[B" || k === "j") return move(0, 1);
    if (k === "\r" || k === "\n") return act("menu");
    if (k === "g") return toggleView();
    if (k >= "1" && k <= String(VIEWS.length)) return setView(VIEWS[Number(k) - 1].key);
    if (k === "e") return nextEpic();
    if (k === "z" && state.view === "agents") {
      state.showIdle = !state.showIdle;
      return draw();
    }
    if (k === "o") return act("pr");
    if (k === "a") return act("agent");
    if (k === "w") return act("worktree");
    if (k === "i") return act("issue");
    if (k === "r") return refresh(true);
  };
  const onMouse = (b, x, y, press) => {
    if (b === 64) return state.view === "setup" ? setup.move(-1) : move(0, -1);
    if (b === 65) return state.view === "setup" ? setup.move(1) : move(0, 1);
    if (b !== 0 || !press) return;
    const hit = state.hits.find((h) => x - 1 >= h.x0 && x - 1 <= h.x1 && y - 1 >= h.y0 && y - 1 <= h.y1);
    if (!hit) return;
    if (state.view === "setup") {
      const again = hit.key === state.lastHit && Date.now() - state.lastClick < 400;
      state.lastClick = Date.now();
      state.lastHit = hit.key;
      return setup.click(hit.key.replace(/^setup:/, ""), again);
    }
    const field = state.view === "graph" ? "nodeKey" : state.view === "agents" ? "agentKey" : "selKey";
    const again = hit.key === state[field] && Date.now() - state.lastClick < 400;
    state.lastClick = Date.now();
    state[field] = hit.key;
    draw();
    if (again) act("menu");
  };
  const hex = (h) => parseInt(h.slice(0, 2), 16);
  const onReply = (m) => {
    if (m[5] === "6") {
      if (gfx.ch === Number(m[6]) && gfx.cw === Number(m[7])) return;
      [gfx.ch, gfx.cw] = [Number(m[6]), Number(m[7])];
    }
    else if (m[5] === "4" && !gfx.cw && out.columns) [gfx.ch, gfx.cw] = [Math.floor(Number(m[6]) / out.rows), Math.floor(Number(m[7]) / out.columns)];
    else if (m[8] !== undefined) {
      const key = m[8] === "4" ? Number(m[9]) : m[8] === "10" ? "fg" : "bg";
      const rgb = [hex(m[10]), hex(m[11]), hex(m[12])];
      if (String(gfx.colors[key]) === String(rgb)) return;
      gfx.colors[key] = rgb;
    }
    else if (m[13] !== undefined && /i=31\b/.test(m[13]) && /;OK$/.test(m[13])) gfx.ok = true;
    else return;
    clearTimeout(state.replyTimer);
    state.replyTimer = setTimeout(draw, 30);
  };

  process.on("SIGINT", quit);
  process.on("SIGTERM", quit);
  process.on("SIGHUP", quit);
  out.write("\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h\x1b[2J");
  out.write("\x1b]4;1;?\x1b\\\x1b]4;2;?\x1b\\\x1b]4;3;?\x1b\\\x1b]4;4;?\x1b\\\x1b]4;5;?\x1b\\\x1b]4;6;?\x1b\\\x1b]4;8;?\x1b\\\x1b]10;?\x1b\\\x1b]11;?\x1b\\");
  out.write("\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\");
  probe();
  out.on("resize", () => {
    gfx.cw = 0;
    probe();
    draw();
  });
  process.stdin.setRawMode(true);
  process.stdin.resume();
  process.stdin.on("data", (buf) => {
    const re =
      /\x1b\[<(\d+);(\d+);(\d+)([Mm])|\x1b\[(\d+);(\d+);(\d+)t|\x1b\](\d+)(?:;(\d+))?;rgb:([0-9a-f]+)\/([0-9a-f]+)\/([0-9a-f]+)(?:\x07|\x1b\\)|\x1b_G([^\x1b]*)\x1b\\|\x1b\[[A-DZ]|\x1b|[\s\S]/gi;
    for (const m of buf.toString().matchAll(re)) {
      if (m[1] !== undefined) onMouse(Number(m[1]), Number(m[2]), Number(m[3]), m[4] === "M");
      else if (m[5] !== undefined || m[8] !== undefined || m[13] !== undefined) onReply(m);
      else onKey(m[0]);
    }
  });
  if (DEMO) {
    if (state.view === "setup") setup.open();
    draw();
    apply(loadDemo(), false);
    return;
  }
  try {
    watch(STATE_DIR, (_, name) => {
      if (name !== "board.json") return;
      clearTimeout(state.watchTimer);
      state.watchTimer = setTimeout(() => apply(readShared(), false), 50);
    });
  } catch {}
  stopWatching = watchAgents(onAgentEvent);
  if (state.view === "setup") setup.open();
  draw();
  tick();
  setInterval(tick, 5000);
}
