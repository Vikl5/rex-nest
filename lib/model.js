import { readFileSync } from "node:fs";
import { mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { CACHE_DIR, FILTER, HERE, RECENT_MERGE, SHOW_ALL, STALE_AGENT, STALE_WORKTREE, TICKET_RE } from "./config.js";
import { host, hostError, hostName } from "./hosts/index.js";
import { loadAgents } from "./sources/rex.js";
import { loadWorktrees } from "./sources/worktrees.js";
import { TONE, TONE_ORDER } from "./tones.js";
import { phaseOf, tracker, trackerError } from "./trackers/index.js";
import { humanize } from "./util.js";

export const titleOf = (t) => (t.issue?.title || t.title || "").replace(/^./, (ch) => ch.toUpperCase());

function assess(t) {
  const open = t.prs.filter((p) => p.state === "OPEN");
  const agentNeeds = t.agents.find((a) => a.state === "needs");
  const agentBusy = t.agents.find((a) => /work|busy|run|think/.test(a.state));
  const failing = open.find((p) => p.ci === "FAILURE" || p.ci === "ERROR");
  const conflict = open.find((p) => p.mergeable === "CONFLICTING");
  const changes = open.find((p) => p.review === "CHANGES_REQUESTED" || p.openThreads > 0);
  const blockedDep = (p) => p.deps.find((d) => d.merged === false || (d.branch && d.merged !== true));
  const ready = open.filter((p) => !p.draft && p.ci === "SUCCESS" && p.review === "APPROVED" && p.mergeable !== "CONFLICTING");
  const mergeNow = ready.find((p) => !blockedDep(p));
  const pending = open.find((p) => p.ci === "PENDING" || p.ci === "EXPECTED");
  const inReview = open.find((p) => !p.draft && p.review === "REVIEW_REQUIRED");
  const draft = open.find((p) => p.draft);
  const unpushed = t.worktrees.find((w) => w.unpushed > 0 || w.dirty > 0);
  const untracked = (w) => w.host !== "other" && w.host !== host?.type;
  const noPR = t.worktrees.find((w) => host && w.host === host.type && !t.prs.some((p) => p.repo === w.repo && p.head === w.branch));
  const ref = (p) => `${p.repo} #${p.number}`;
  const issueBlocked = t.issue?.blockedBy?.[0];
  const tracked = tracker?.name;

  const num = (p) => `${p.repo} #${p.number}`;
  const plural = (n, w) => `${n} ${w}${n === 1 ? "" : "s"}`;

  if (agentNeeds) return ["you", `Answer the agent "${agentNeeds.name}"`, "◆ agent needs you"];
  if (failing) return ["broken", `Fix failing checks on ${ref(failing)}`, `✗ checks · ${num(failing)}`];
  if (conflict) return ["broken", `Resolve merge conflicts on ${ref(conflict)}`, `✗ conflicts · ${num(conflict)}`];
  if (changes)
    return changes.openThreads > 0
      ? ["you", `Reply to ${plural(changes.openThreads, "open review comment")} on ${ref(changes)}`, `✎ ${plural(changes.openThreads, "comment")} · #${changes.number}`]
      : ["you", `Address requested changes on ${ref(changes)}`, `✗ changes · ${num(changes)}`];
  if (mergeNow) {
    const others = ready.filter((p) => p !== mergeNow && !blockedDep(p));
    return ["ready", `Merge ${ref(mergeNow)}${others.length ? ` (then ${others.map(ref).join(", ")})` : ""}`, `✓ merge ${num(mergeNow)}`];
  }
  if (agentBusy) return ["busy", `Agent working: "${agentBusy.name}"`, "◐ agent working"];
  if (ready.length) {
    const d = blockedDep(ready[0]);
    const dep = d.number ? `${d.repo} #${d.number}` : d.branch;
    return ["waiting", `${ref(ready[0])} is approved; merge ${dep} first`, `⇢ after ${dep}`];
  }
  if (t.prs.length && t.prs.every((p) => p.state !== "OPEN")) {
    const status = t.issue?.status;
    if (t.issue?.phase === "done")
      return ["done", t.worktrees.length ? "Done; worktree can be removed" : "Merged and closed", "✓ done"];
    if (!status) return ["done", "All PRs merged", "✓ merged"];
    const after = issueBlocked ? ` (blocked by ${issueBlocked.key}, ${issueBlocked.status})` : "";
    const afterShort = issueBlocked ? ` · after ${issueBlocked.key}` : "";
    if (t.issue.phase === "test") return ["waiting", `Merged; waiting to be tested${after}`, `◌ in test${afterShort}`];
    if (t.issue.phase === "review") return ["waiting", `Merged; waiting for review in ${tracked}`, `◌ ${tracked} review`];
    if (t.issue.phase === "waiting") return ["waiting", `Merged; ${status.toLowerCase()}`, `◌ ${status.toLowerCase()}`];
    return ["idle", `PRs merged, but ${tracked} still says ${status}`, `✓ merged · ${tracked}: ${status}`];
  }
  if (issueBlocked) return ["waiting", `Blocked in ${tracked} by ${issueBlocked.key} (${issueBlocked.status})`, `⇢ blocked by ${issueBlocked.key}`];
  if (pending) return ["waiting", `Checks running on ${ref(pending)}`, `◌ checks · ${num(pending)}`];
  if (inReview) return ["waiting", `Waiting for review on ${ref(inReview)}`, `◌ in review · ${num(inReview)}`];
  if (draft) return ["idle", `Mark ${ref(draft)} ready for review`, `○ draft · ${num(draft)}`];
  if (open.length) return ["waiting", `${ref(open[0])} is open`, `○ open · ${num(open[0])}`];
  if (unpushed && !untracked(unpushed))
    return [
      "idle",
      `Push ${unpushed.repo}/${unpushed.branch} (${unpushed.dirty ? "uncommitted changes" : `${unpushed.unpushed} unpushed`})`,
      unpushed.dirty ? `✎ uncommitted · ${unpushed.repo}` : `↑ push · ${unpushed.repo}`,
    ];
  if (noPR) return ["idle", `Open a PR for ${noPR.repo}/${noPR.branch}`, `○ no PR · ${noPR.repo}`];
  const elsewhere = t.worktrees.find(untracked);
  if (elsewhere) return ["idle", `${hostName(elsewhere.host)} branch; PR status not tracked`, `○ ${elsewhere.host}`];
  return ["idle", "Nothing pending", "—"];
}

const bucketOf = (phase) => (phase === "waiting" ? "progress" : phase);

const withPhases = (epic) => ({
  ...epic,
  url: tracker.url(epic.key),
  children: epic.children.map((c) => {
    const phase = phaseOf(c.status, c.category);
    return { ...c, phase, bucket: bucketOf(phase), url: tracker.url(c.key) };
  }),
});

// Fetches every source: the slow, networked part of a refresh. The result is
// plain JSON, so boards can share it and rebuild from it.
async function gather() {
  const errors = [];
  const safe = (label, p, fallback) =>
    p.catch((e) => {
      errors.push(`${label}: ${String(e.stderr || e.message).split("\n")[0]}`);
      return fallback;
    });

  const [worktrees, { prs, reviewRequests }, agents] = await Promise.all([
    safe("worktrees", loadWorktrees(), []),
    host ? safe(host.name.toLowerCase(), host.pullRequests(), { prs: [], reviewRequests: [] }) : { prs: [], reviewRequests: [] },
    safe("rex agents", loadAgents(), []),
  ]);
  if (host) {
    for (const p of prs) p.deps = host.dependencies(p, prs);
    await host.resolveDeps(prs.filter((p) => p.ticket).flatMap((p) => p.deps.filter((d) => d.number && d.merged === null)));
  }

  const keys = [...new Set([...prs, ...agents, ...worktrees].map((x) => x.ticket).filter(Boolean))].filter((k) => !FILTER || k === FILTER);
  if (hostError) errors.push(`git: ${hostError}`);
  if (trackerError) errors.push(`tracker: ${trackerError}`);
  const label = tracker?.name.toLowerCase();
  const issues = tracker && !tracker.setup ? await safe(label, tracker.issues(keys), null) : null;
  return { worktrees, prs, reviewRequests, agents, issues: issues && Object.fromEntries(issues), errors, epics: [] };
}

// Joins the sources into tickets and decides each ticket's tone and next step.
// Runs no commands, so a board can call it again whenever its agents change.
function build(raw) {
  const { worktrees, prs, reviewRequests, agents, issues, errors } = raw;
  const now = Date.now();
  const byKey = new Map();
  const get = (key) => {
    if (!byKey.has(key)) byKey.set(key, { key, prs: [], worktrees: [], agents: [], title: "" });
    return byKey.get(key);
  };

  for (const p of prs) {
    if (!p.ticket) continue;
    const t = get(p.ticket);
    t.prs.push(p);
    if (!t.title) t.title = p.title.replace(TICKET_RE, "").replace(/^[\s:]+/, "").replace(/^\w+(\([^)]*\))?!?:\s*/, "");
  }
  const looseAgents = [];
  for (const a of agents) {
    const fresh = a.state !== "done" || a.unread || now - a.at < STALE_AGENT;
    if (!fresh && !SHOW_ALL) continue;
    if (a.ticket) get(a.ticket).agents.push(a);
    else looseAgents.push(a);
  }
  for (const w of worktrees) {
    if (!w.ticket) continue;
    get(w.ticket).worktrees.push(w);
  }

  let tickets = [...byKey.values()];
  for (const t of tickets) {
    if (!t.title && t.agents[0]) t.title = t.agents[0].name.replace(TICKET_RE, "").trim();
    if (!t.title && t.worktrees[0]) t.title = humanize(t.worktrees[0].branch);
    t.prs.sort((a, b) => (a.state === "MERGED") - (b.state === "MERGED") || a.repo.localeCompare(b.repo));
    t.agents.sort((a, b) => b.at - a.at);
  }
  // Every key prefix seen, before inactive tickets are dropped, for the setup screen.
  const prefixes = {};
  for (const t of tickets) prefixes[t.key.split("-")[0]] = (prefixes[t.key.split("-")[0]] ?? 0) + 1;
  if (FILTER) tickets = tickets.filter((t) => t.key === FILTER);

  for (const t of tickets) {
    const i = issues?.[t.key];
    t.url = tracker?.url(t.key) ?? null;
    t.issue = i && { ...i, phase: phaseOf(i.status, i.category) };
  }

  for (const t of tickets) [t.tone, t.next, t.short] = assess(t);
  const isActive = (t) => {
    if (t.prs.some((p) => p.state === "OPEN") || t.agents.length) return true;
    if (t.issue?.status && t.issue.phase !== "done" && t.prs.length && t.prs.every((p) => p.state !== "OPEN")) return true;
    if (t.prs.some((p) => now - p.mergedAt < RECENT_MERGE)) return t.issue?.phase !== "done";
    if (t.prs.length) return false;
    return t.worktrees.some((w) => now - w.touched < STALE_WORKTREE);
  };
  const hidden = SHOW_ALL || FILTER ? 0 : tickets.filter((t) => !isActive(t)).length;
  if (!SHOW_ALL && !FILTER) tickets = tickets.filter(isActive);
  const lastActivity = (t) => Math.max(0, ...t.prs.map((p) => p.updatedAt), ...t.agents.map((a) => a.at), ...t.worktrees.map((w) => w.touched));
  tickets.sort((a, b) => TONE_ORDER.indexOf(a.tone) - TONE_ORDER.indexOf(b.tone) || lastActivity(b) - lastActivity(a));
  looseAgents.sort((a, b) => (b.state === "needs") - (a.state === "needs") || b.at - a.at);

  return {
    prefixes,
    tickets,
    loose: FILTER ? [] : looseAgents,
    reviewRequests: FILTER ? [] : reviewRequests,
    errors,
    tracker: tracker && { name: tracker.name, on: Boolean(issues), setup: tracker.setup },
    hidden,
    epics: raw.epics,
    raw,
  };
}

export async function collect() {
  const raw = await gather();
  const data = build(raw);
  if (raw.issues && tracker.epics) {
    const epicKeys = [...new Set(data.tickets.map((t) => (t.issue?.isEpic ? t.key : t.issue?.parent)).filter(Boolean))];
    raw.epics = (await tracker.epics(epicKeys).catch((e) => {
      raw.errors.push(`${tracker.name.toLowerCase()} epics: ${String(e.message).split("\n")[0]}`);
      return [];
    })).map(withPhases);
    data.epics = raw.epics;
  }
  return data;
}

// The same tickets with a new list of agents, without fetching anything else.
export function rebuild(data, agents) {
  return build({ ...data.raw, agents });
}

const CACHE = join(CACHE_DIR, "latest.json");

export async function cache(data) {
  await mkdir(CACHE_DIR, { recursive: true }).catch(() => {});
  await writeFile(CACHE, toJSON(data)).catch(() => {});
}

export function toJSON({ tickets, loose, reviewRequests, errors, tracker, epics = [] }) {
  return JSON.stringify(
    {
      tickets: tickets.map((t) => ({
        key: t.key,
        title: titleOf(t),
        tone: t.tone,
        label: TONE[t.tone].label,
        next: t.next,
        short: t.short,
        issue: { tracker: tracker?.name ?? null, url: t.url, status: t.issue?.status ?? null },
        prs: t.prs.map((p) => ({ repo: p.repo, number: p.number, url: p.url, state: p.state, draft: p.draft, ci: p.ci, review: p.review })),
        worktrees: t.worktrees.map((w) => ({ repo: w.repo, branch: w.branch, path: w.path })),
        agents: t.agents.map((a) => ({ name: a.name, state: a.state, place: a.place, sessionId: a.sessionId, windowId: a.windowId, blockId: a.blockId, at: a.at, message: a.message })),
      })),
      otherAgents: loose.map((a) => ({ name: a.name, state: a.state, place: a.place, sessionId: a.sessionId, windowId: a.windowId, blockId: a.blockId })),
      reviewRequests: reviewRequests.map((r) => ({ repo: r.repo, number: r.number, url: r.url, title: r.title })),
      tracker: tracker?.name ?? null,
      errors,
      epics,
      generatedAt: Math.floor(Date.now() / 1000),
    },
    null,
    2,
  );
}

export function loadDemo() {
  const now = Date.now();
  const walk = (v) => {
    if (Array.isArray(v)) return v.map(walk);
    if (!v || typeof v !== "object") return v;
    const out = {};
    for (const [k, x] of Object.entries(v)) {
      if (["at", "createdAt", "updatedAt", "touched"].includes(k) && typeof x === "number" && x <= 0) out[k] = now + x * 60_000;
      else out[k] = walk(x);
    }
    return out;
  };
  return { ...walk(JSON.parse(readFileSync(join(HERE, "..", "assets", "demo.json"), "utf8"))), at: now };
}
