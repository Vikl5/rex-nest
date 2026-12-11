import { DAY } from "../config.js";
import { TONE, TONE_ORDER, c, color } from "../tones.js";

const visible = (s) => s.replace(/\x1b\[[0-9;]*m/g, "");

const width = (s) => [...visible(s)].length;

const pad = (s, n) => s + " ".repeat(Math.max(0, n - width(s)));

const cut = (s, n) => {
  const chars = [...s.replace(/\s+/g, " ").trim()];
  return chars.length <= n ? chars.join("") : `${chars.slice(0, Math.max(0, n - 1)).join("")}…`;
};

const ago = (ms) => {
  if (!ms) return "";
  const d = Date.now() - ms;
  if (d < 60_000) return "just now";
  if (d < 3_600_000) return `${Math.floor(d / 60_000)}m ago`;
  if (d < DAY) return `${Math.floor(d / 3_600_000)}h ago`;
  return `${Math.floor(d / DAY)}d ago`;
};

function ciBadge(p) {
  if (p.state === "MERGED") return c.dim("");
  switch (p.ci) {
    case "SUCCESS": return c.green("✓ checks");
    case "FAILURE":
    case "ERROR": return c.red("✗ checks");
    case "PENDING":
    case "EXPECTED": return c.yellow("◌ checks");
    default: return c.gray("· no checks");
  }
}

function reviewBadge(p) {
  if (p.state === "MERGED") return "";
  if (p.openThreads > 0) return c.yellow(`✎ ${p.openThreads} comment${p.openThreads > 1 ? "s" : ""}`);
  switch (p.review) {
    case "APPROVED": return c.green("✓ approved");
    case "CHANGES_REQUESTED": return c.red("✗ changes");
    case "REVIEW_REQUIRED": return c.gray("◌ in review");
    default: return c.gray("· no review");
  }
}

function prState(p) {
  if (p.state === "MERGED") return c.purple(`merged ${ago(p.mergedAt)}`);
  if (p.state === "CLOSED") return c.gray("closed");
  if (p.draft) return c.gray("draft");
  if (p.mergeable === "CONFLICTING") return c.red("conflicts");
  if (p.mergeState === "BEHIND") return c.yellow("behind");
  return c.white("open");
}

function agentBadge(a) {
  if (a.state === "needs") return c.yellow("◆ needs you");
  if (/work|busy|run|think/.test(a.state)) return c.blue("◐ working");
  if (/err|fail/.test(a.state)) return c.red("✗ error");
  if (a.unread) return c.green("● finished");
  return c.gray(`○ ${a.state}`);
}

function statusPill(issue) {
  if (!issue?.status) return "";
  const [fg, bg] = issue.category === "done" ? [194, 22] : issue.category === "doing" ? [195, 25] : [255, 239];
  return c.pill(fg, bg)(` ${issue.status} `);
}

export function render({ tickets, loose, reviewRequests, errors, tracker, hidden }) {
  const W = Math.max(70, Math.min(process.stdout.columns || 110, 140));
  const out = [];
  const counts = Object.fromEntries(TONE_ORDER.map((k) => [k, tickets.filter((t) => t.tone === k).length]));
  const stamp = new Date().toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });

  const summary = [
    counts.you && c.yellow(`◆ ${counts.you} need you`),
    counts.broken && c.red(`✗ ${counts.broken} broken`),
    counts.ready && c.green(`✓ ${counts.ready} ready to merge`),
    counts.busy && c.blue(`◐ ${counts.busy} in progress`),
    counts.waiting && c.purple(`◌ ${counts.waiting} waiting`),
    reviewRequests.length && c.white(`◉ ${reviewRequests.length} review request${reviewRequests.length > 1 ? "s" : ""}`),
  ].filter(Boolean);
  const head = ` ${c.bold(c.white("NEST"))}  ${c.gray(`${tickets.length} ticket${tickets.length === 1 ? "" : "s"}`)}   ${summary.join(c.gray("  ·  "))}`;
  out.push("", pad(head, W - 6) + c.gray(stamp), c.gray(` ${"─".repeat(W - 2)}`));

  if (!tickets.length) out.push("", c.gray("   Nothing active. Try --all."));

  const repoW = Math.min(24, Math.max(8, ...tickets.flatMap((t) => [...t.prs.map((p) => p.repo.length), ...t.worktrees.map((w) => w.repo.length)])));

  for (const t of tickets) {
    const tone = TONE[t.tone];
    const bar = color ? `\x1b[38;5;${tone.bar}m▌\x1b[0m` : "|";
    const line = (s = "") => out.push(` ${bar} ${s}`);
    const raw = t.issue?.title || t.title || "";
    const title = raw && raw[0].toUpperCase() + raw.slice(1);
    const pill = statusPill(t.issue);
    const left = `${c.bold(tone.fg(t.key))}  `;
    const room = W - 6 - width(left) - width(pill) - 1;
    out.push("");
    line(`${left}${c.bold(c.white(cut(title, room)))}${" ".repeat(Math.max(1, room - width(cut(title, room)) + 1))}${pill}`);
    line(`${tone.fg("→")} ${tone.fg(t.next)}`);

    for (const b of t.issue?.blockedBy ?? []) line(`  ${c.yellow("⇢")} ${c.gray("blocked by")} ${c.white(b.key)} ${c.gray(`(${b.status})`)}`);

    for (const p of t.prs) {
      const deps = p.deps
        .filter((d) => p.state !== "MERGED")
        .map((d) => {
          const name = d.number ? `${d.repo} #${d.number}` : `${d.branch}`;
          return d.merged ? c.dim(c.green(`✓ after ${name}`)) : c.yellow(`⇢ after ${name}`);
        })
        .join(" ");
      const num = c.gray(`#${String(p.number).padEnd(5)}`);
      const row = `  ${pad(c.white(cut(p.repo, repoW)), repoW)}  ${num} ${pad(prState(p), 14)} ${pad(ciBadge(p), 11)} ${pad(reviewBadge(p), 13)} ${deps}`;
      line(p.state === "MERGED" ? c.dim(visible(row)) : row);
    }

    for (const w of t.worktrees.filter((w) => !t.prs.some((p) => p.repo === w.repo && p.head === w.branch))) {
      const bits = [
        w.host === "bitbucket" ? c.blue("bitbucket") : c.gray("no PR"),
        w.dirty ? c.yellow(`✎ ${w.dirty} uncommitted`) : "",
        w.unpushed ? c.yellow(`↑ ${w.unpushed} unpushed`) : "",
        w.unpushed === null ? c.gray("not pushed") : "",
        c.gray(ago(w.lastCommit)),
      ].filter(Boolean);
      line(`  ${pad(c.white(cut(w.repo, repoW)), repoW)}  ${c.gray(cut(w.branch, 34))}  ${bits.join(c.gray(" · "))}`);
    }

    for (const a of t.agents) {
      const badge = agentBadge(a);
      const meta = c.gray(`${a.place} · ${ago(a.at)}`);
      const fixed = `  ${pad(badge, 13)} ${meta}  `;
      const msg = cut(a.message.replace(/^#+\s*/, ""), W - 6 - width(fixed) - 2);
      line(`${fixed}${c.italic(c.gray(`“${msg}”`))}`);
    }
  }

  if (loose.length) {
    out.push("", c.gray(` ${"─".repeat(W - 2)}`), ` ${c.gray("Other agents")}`);
    for (const a of loose) {
      const fixed = `   ${pad(agentBadge(a), 13)} ${c.white(cut(a.name, 34))}  ${c.gray(`${a.place} · ${ago(a.at)}`)}`;
      out.push(fixed);
    }
  }

  if (reviewRequests.length) {
    out.push("", c.gray(` ${"─".repeat(W - 2)}`), ` ${c.gray("Waiting for your review")}`);
    const rw = Math.min(24, Math.max(...reviewRequests.map((r) => r.repository.name.length)));
    for (const r of reviewRequests)
      out.push(`   ${pad(c.white(cut(r.repository.name, rw)), rw)}  ${c.gray(`#${String(r.number).padEnd(5)}`)} ${cut(r.title, W - rw - 30)} ${c.gray(`@${r.author?.login ?? "?"}`)}`);
  }

  const notes = [...errors.map((e) => c.red(`! ${e}`))];
  if (hidden) notes.push(c.gray(`${hidden} stale ticket${hidden > 1 ? "s" : ""} hidden (merged or untouched for 7+ days): rex-nest --all`));
  if (!tracker) notes.push(c.gray("No issue tracker: set tracker in the config for ticket status and blocked-by links"));
  else if (tracker.setup) notes.push(c.gray(`${tracker.name} off: ${tracker.setup}`));
  out.push("", ...notes.map((n) => ` ${n}`), "");
  return out.join("\n");
}
