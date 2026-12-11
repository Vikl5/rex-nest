import { DAY } from "../config.js";
import { titleOf } from "../model.js";

const st = (code) => (s) => `\x1b[${code}m${s}\x1b[0m`;

export const S = {
  text: st("39"),
  bold: st("1"),
  muted: st("90"),
  red: st("31"),
  green: st("32"),
  yellow: st("33"),
  blue: st("34"),
  magenta: st("35"),
  cyan: st("36"),
  bRed: st("1;31"),
  bGreen: st("1;32"),
  bYellow: st("1;33"),
  bBlue: st("1;34"),
  bMagenta: st("1;35"),
  bCyan: st("1;36"),
  bMuted: st("1;90"),
};

export const TONE_STYLE = {
  review: [S.cyan, S.bCyan],
  you: [S.yellow, S.bYellow],
  broken: [S.red, S.bRed],
  ready: [S.green, S.bGreen],
  busy: [S.blue, S.bBlue],
  waiting: [S.magenta, S.bMagenta],
  idle: [S.muted, S.bold],
  done: [S.green, S.bGreen],
};

export const COLUMNS = [
  { title: "NEEDS YOU", tones: ["you", "broken"], style: S.bYellow },
  { title: "TO REVIEW", tones: ["review"], style: S.bCyan },
  { title: "READY TO MERGE", tones: ["ready"], style: S.bGreen },
  { title: "IN PROGRESS", tones: ["busy"], style: S.bBlue },
  { title: "WAITING", tones: ["waiting"], style: S.bMagenta },
  { title: "UP NEXT", tones: ["idle", "done"], style: S.bMuted },
];

export const BOXES = {
  round: { tl: "╭", tr: "╮", bl: "╰", br: "╯", h: "─", v: "│" },
  heavy: { tl: "┏", tr: "┓", bl: "┗", br: "┛", h: "━", v: "┃" },
};

export const CARD_H = 5;

export const DETAIL_H = 10;

export const len = (s) => [...s].length;

export function fit(segs, w) {
  let out = "";
  let used = 0;
  for (const [text, style] of segs) {
    if (used >= w) break;
    let chars = [...String(text).replace(/[\r\n\t]+/g, " ")];
    if (used + chars.length > w) chars = [...chars.slice(0, Math.max(0, w - used - 1)), "…"];
    const piece = chars.join("");
    used += chars.length;
    out += style ? style(piece) : piece;
  }
  return out + " ".repeat(Math.max(0, w - used));
}

export function spread(left, right, w) {
  const rw = right.reduce((n, [t]) => n + len(String(t)), 0);
  if (!rw || rw + 2 > w) return fit(left, w);
  return fit(left, w - rw - 1) + " " + fit(right, rw);
}

export function frameTop(w, box, border, title = [], right = []) {
  const tw = title.reduce((n, [t]) => n + len(String(t)), 0);
  const rw = right.reduce((n, [t]) => n + len(String(t)), 0);
  const inner = w - 2;
  if (!tw) return border(box.tl + box.h.repeat(inner) + box.tr);
  const titleW = Math.min(tw, inner - 4 - (rw ? rw + 3 : 0));
  const fill = inner - 3 - titleW - (rw ? rw + 3 : 0);
  return (
    border(`${box.tl}${box.h} `) +
    fit(title, titleW) +
    border(` ${box.h.repeat(Math.max(0, fill))}`) +
    (rw ? border(" ") + fit(right, rw) + border(` ${box.h}`) : "") +
    border(box.tr)
  );
}

export const frameBottom = (w, box, border, footer = []) => frameTop(w, { ...box, tl: box.bl, tr: box.br }, border, footer);

export const frameRow = (w, box, border, segs) => frameRaw(box, border, fit(segs, w - 4));

export const frameRaw = (box, border, inner) => border(box.v) + " " + inner + " " + border(box.v);

export function shortAgo(ms) {
  if (!ms) return "";
  const d = Date.now() - ms;
  if (d < 3_600_000) return `${Math.max(1, Math.floor(d / 60_000))}m`;
  if (d < DAY) return `${Math.floor(d / 3_600_000)}h`;
  return `${Math.floor(d / DAY)}d`;
}

const lastTouched = (t) => Math.max(0, ...t.prs.map((p) => p.updatedAt), ...t.agents.map((a) => a.at), ...t.worktrees.map((w) => w.touched));

export function prRow(p, repoW) {
  const state =
    p.state === "MERGED" ? ["merged", S.magenta]
    : p.state === "CLOSED" ? ["closed", S.muted]
    : p.draft ? ["draft", S.muted]
    : p.mergeable === "CONFLICTING" ? ["conflicts", S.red]
    : p.mergeState === "BEHIND" ? ["behind", S.yellow]
    : ["open", S.text];
  const ci =
    p.state === "MERGED" ? ["", null]
    : p.ci === "SUCCESS" ? ["✓ checks", S.green]
    : p.ci === "FAILURE" || p.ci === "ERROR" ? ["✗ checks", S.red]
    : p.ci === "PENDING" || p.ci === "EXPECTED" ? ["◌ checks", S.yellow]
    : ["· no checks", S.muted];
  const review =
    p.state === "MERGED" ? ["", null]
    : p.openThreads > 0 ? [`✎ ${p.openThreads} comment${p.openThreads > 1 ? "s" : ""}`, S.yellow]
    : p.review === "APPROVED" ? ["✓ approved", S.green]
    : p.review === "CHANGES_REQUESTED" ? ["✗ changes", S.red]
    : p.review === "REVIEW_REQUIRED" ? ["◌ in review", S.muted]
    : ["· no review", S.muted];
  const deps = p.state === "MERGED" ? [] : p.deps.map((d) => {
    const name = d.number ? `${d.repo} #${d.number}` : d.branch;
    return d.merged ? [`  ✓ after ${name}`, S.muted] : [`  ⇢ after ${name}`, S.yellow];
  });
  const pad = (s, n) => s + " ".repeat(Math.max(0, n - len(s)));
  return [
    ["⎇ ", S.muted],
    [pad(p.repo, repoW), S.text],
    [pad(` #${p.number}`, 8), S.muted],
    [pad(state[0], 11), state[1]],
    [pad(ci[0], 12), ci[1]],
    [pad(review[0], 14), review[1]],
    ...deps,
  ];
}

export function agentRow(a) {
  const badge =
    a.state === "needs" ? ["◆ needs you", S.yellow]
    : /work|busy|run|think/.test(a.state) ? ["◐ working", S.blue]
    : /err|fail/.test(a.state) ? ["✗ error", S.red]
    : a.unread ? ["● finished", S.green]
    : [`○ ${a.state}`, S.muted];
  const msg = a.message.replace(/^#+\s*/, "").replace(/\s+/g, " ");
  return [
    ["◇ ", S.muted],
    [badge[0].padEnd(14), badge[1]],
    [`${a.place} · ${shortAgo(a.at)} ago   `, S.muted],
    [msg ? `“${msg}”` : a.name, S.text],
  ];
}

export function worktreeRow(w) {
  const bits = [
    w.host === "bitbucket" ? "bitbucket" : "no PR",
    w.dirty ? `✎ ${w.dirty} uncommitted` : "",
    w.unpushed ? `↑ ${w.unpushed} unpushed` : "",
    w.unpushed === null ? "not pushed" : "",
    `${shortAgo(w.lastCommit)} ago`,
  ].filter(Boolean);
  return [
    ["⌂ ", S.muted],
    [`${w.repo}  `, S.text],
    [`${w.branch}  `, S.muted],
    [bits.join(" · "), w.dirty || w.unpushed ? S.yellow : S.muted],
  ];
}

export function cardText(it) {
  if (it.kind === "ticket") return [it.t.key, shortAgo(lastTouched(it.t)), titleOf(it.t), it.t.short];
  if (it.kind === "review") {
    const r = it.r;
    return [`${r.repository.name} #${r.number}`, shortAgo(Date.parse(r.createdAt)), r.title, `@${r.author?.login ?? "?"}  +${r.additions ?? 0} −${r.deletions ?? 0}`];
  }
  const a = it.a;
  const foot =
    it.tone === "you" ? "◆ needs you"
    : it.tone === "busy" ? "◐ working"
    : it.tone === "broken" ? "✗ error"
    : a.unread ? "● finished"
    : `○ ${a.state}`;
  return [`Agent · ${a.place}`, shortAgo(a.at), a.name, foot];
}
