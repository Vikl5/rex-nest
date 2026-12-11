import { homedir } from "node:os";
import { DAY, SHOW_ALL } from "../config.js";
import { titleOf } from "../model.js";
import { S, TONE_STYLE, fit, shortAgo, spread } from "./term.js";

const AGENT_GROUPS = [
  { title: "NEEDS YOU", glyph: "◆", test: (it) => it.tone === "you" },
  { title: "ERROR", glyph: "✗", test: (it) => it.tone === "broken" },
  { title: "WORKING", glyph: "◐", test: (it) => it.tone === "busy" },
  { title: "YOUR OPEN PRS", glyph: "⎇", prs: true, test: () => false },
  { title: "FINISHED", glyph: "●", tone: "done", test: (it) => it.tone === "idle" && it.a.unread },
  { title: "IDLE", glyph: "○", test: () => true },
];

const agentTone = (a) =>
  a.state === "needs" ? "you" : /work|busy|run|think/.test(a.state) ? "busy" : /err|fail/.test(a.state) ? "broken" : "idle";

export function agentModel(state) {
  const allAgents = () => {
    const d = state.data;
    if (!d) return [];
    const seen = new Set();
    return [
      ...d.tickets.flatMap((t) => t.agents.map((a) => ({ ...a, ticket: a.ticket ?? t.key }))),
      ...d.loose,
    ].filter((a) => !seen.has(a.blockId) && seen.add(a.blockId));
  };
  const matches = (a) => {
    const words = state.query.toLowerCase().split(/\s+/).filter(Boolean);
    if (!words.length) return true;
    const hay = [a.name, a.ticket, a.place, a.cwd, a.message, a.screen?.prompt, a.screen?.recap, a.screen?.hay].filter(Boolean).join(" ").toLowerCase();
    return words.every((w) => hay.includes(w));
  };
  const mentionsPR = (a, p) =>
    Boolean(a.screen) && (a.screen.mentions.includes(`${p.repo}#${p.number}`) || (a.screen.numbers.includes(p.number) && a.screen.hay.includes(p.repo.toLowerCase())));
  const recent = (list) => [...list].sort((x, y) => y.at - x.at);
  const prEntries = () => {
    const agents = allAgents();
    return (state.data?.tickets ?? []).flatMap((t) =>
      t.prs
        .filter((p) => p.state === "OPEN")
        .map((p) => {
          const linked = recent(agents.filter((a) => mentionsPR(a, p)));
          const own = recent(agents.filter((a) => a.ticket === t.key));
          const focus = (a) => new Set([...a.screen.mentions.map((m) => Number(m.split("#")[1])), ...a.screen.numbers]).size;
          const agent =
            recent(agents.filter((a) => a.branch && a.branch === p.head))[0] ??
            own.find((a) => linked.includes(a)) ??
            own[0] ??
            recent(agents.filter((a) => a.ticket && `${p.title} ${p.head} ${p.body}`.toUpperCase().includes(a.ticket)))[0] ??
            [...linked].sort((x, y) => focus(x) - focus(y))[0] ??
            null;
          return { kind: "pr", key: `pr:${p.url}`, tone: t.tone, p, t, a: agent, linked: agent ? [...new Set([agent, ...linked])] : [] };
        }),
    );
  };
  const agentItems = () => {
    const prs = prEntries();
    const covered = new Set(prs.flatMap((e) => e.linked.map((a) => a.blockId)));
    const its = allAgents()
      .map((a) => ({ kind: "agent", key: `agent:${a.blockId}`, tone: agentTone(a), a }))
      .filter((it) => (state.query ? matches(it.a) : SHOW_ALL || it.tone !== "idle" || Date.now() - it.a.at < 7 * DAY))
      .filter((it) => it.tone === "you" || it.tone === "busy" || it.tone === "broken" || !covered.has(it.a.blockId));
    const prShown = state.query
      ? prs.filter((e) => matches({ name: `${e.t.key} ${titleOf(e.t)} ${e.p.repo} #${e.p.number} ${e.p.title ?? ""}` }) || (e.a && matches(e.a)))
      : prs;
    return AGENT_GROUPS.map((g) => {
      if (g.prs) return { g, items: prShown };
      const mine = its.filter((it) => !it.group && g.test(it)).sort((x, y) => y.a.at - x.a.at);
      for (const it of mine) it.group = g;
      if (g.title === "IDLE" && !state.showIdle && !state.query) return { g, items: [], hidden: mine.length };
      return { g, items: mine };
    });
  };
  const agentList = () => agentItems().flatMap((g) => g.items);
  return { allAgents, matches, mentionsPR, recent, prEntries, agentItems, agentList };
}

const prChips = (p) => [
  p.draft ? ["draft", S.muted] : p.mergeable === "CONFLICTING" ? ["conflicts", S.red] : ["ready for review", S.text],
  ["  ", null],
  p.ci === "SUCCESS" ? ["✓ checks", S.green] : p.ci === "FAILURE" || p.ci === "ERROR" ? ["✗ checks", S.red] : p.ci ? ["◌ checks", S.yellow] : ["· no checks", S.muted],
  ["  ", null],
  p.openThreads > 0 ? [`✎ ${p.openThreads} comment${p.openThreads > 1 ? "s" : ""}`, S.yellow]
  : p.review === "APPROVED" ? ["✓ approved", S.green]
  : p.review === "CHANGES_REQUESTED" ? ["✗ changes requested", S.red]
  : ["◌ not reviewed", S.muted],
];

const nextOf = (a) => (a?.screen?.next || a?.message || a?.screen?.recap || "").replace(/^#+\s*/, "").replace(/\s+/g, " ");

export function agentsView(view, W, top, height) {
  const { state, agentItems, prEntries, mentionsPR } = view;
  const rows = [];
  const blank = " ".repeat(W);
  let selRow = 0;
  const row = (it, isSel, bar, l1, r1, l2) => {
    if (isSel) selRow = rows.length;
    rows.push({ key: it.key, text: bar + spread(l1, r1, W - 4) + " " });
    rows.push({ key: it.key, text: bar + fit([["   ", null], ...l2], W - 4) + " " });
  };
  for (const { g, items: list, hidden } of agentItems()) {
    if (hidden) {
      if (rows.length) rows.push({ text: blank });
      rows.push({ text: fit([[`  ${g.title} `, S.muted], [String(hidden), S.muted], ["   z", S.bold], [" to show", S.muted]], W) });
      continue;
    }
    if (!list.length) continue;
    const [, gBold] = TONE_STYLE[g.prs ? "ready" : g.tone ?? list[0].tone];
    if (rows.length) rows.push({ text: blank });
    rows.push({ text: fit([[`  ${g.title} `, gBold], [String(list.length), S.muted]], W) });
    for (const it of list) {
      const isSel = it.key === state.agentKey;
      if (it.kind === "pr") {
        const { p, t, a } = it;
        const [, toneBold] = TONE_STYLE[it.tone];
        const bar = isSel ? toneBold(" ┃ ") : "   ";
        row(it, isSel, bar,
          [["⎇  ", toneBold], [t.key, toneBold], ["  ", null], [titleOf(t) || p.title || "", isSel ? S.bold : S.text]],
          [[`${p.repo} #${p.number}`, S.text], [t.issue?.status ? `   ${state.data?.tracker?.name}: ${t.issue.status}` : "", S.muted]],
          [...prChips(p), ["   → ", S.muted], [nextOf(a) || t.next, isSel ? S.text : S.muted]]);
        continue;
      }
      const a = it.a;
      const [, toneBold] = TONE_STYLE[g.tone ?? it.tone];
      const bar = isSel ? toneBold(" ┃ ") : "   ";
      const next = nextOf(a);
      const prs = prEntries().filter((e) => mentionsPR(a, e.p));
      row(it, isSel, bar,
        [[`${g.glyph}  `, toneBold], ...(a.ticket && !a.name.includes(a.ticket) ? [[a.ticket, toneBold], ["  ", null]] : []), [a.name, isSel ? S.bold : S.text]],
        [[a.place, S.muted], [`   ${shortAgo(a.at)} ago`, S.muted]],
        [...prs.flatMap((e) => [[`⎇ ${e.p.repo} #${e.p.number}`, S.text], ["   ", null]]),
          next ? ["→ " + next, S.muted] : a.cwd ? [`⌂ ${a.cwd.replace(homedir(), "~")}`, S.muted] : ["", null]]);
    }
  }
  if (!rows.length) return [blank, fit([[state.query ? `  Nothing matches “${state.query}”.` : "  No agents running in Rex. Agents show up here when Claude Code runs in a Rex pane.", S.muted]], W)];
  let scroll = Math.min(state.agentScroll, Math.max(0, rows.length - height));
  if (selRow < scroll) scroll = Math.max(0, selRow - 1);
  if (selRow + 2 > scroll + height) scroll = selRow + 2 - height;
  state.agentScroll = scroll;
  return rows.slice(scroll, scroll + height).map((r, i) => {
    if (r.key) state.hits.push({ key: r.key, x0: 0, x1: W - 1, y0: top + i, y1: top + i });
    return r.text;
  });
}
