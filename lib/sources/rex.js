import { join } from "node:path";
import { HERE, ticketOf } from "../config.js";
import { git, limit, run } from "../util.js";

export const REX_BIN = process.env.REX_BIN_DIR ? join(process.env.REX_BIN_DIR, "rex") : "rex";

const AGENTS_LUA = join(HERE, "..", "agents.lua");

const REX_STATE = { blocked: "needs", working: "working", done: "done", error: "error", idle: "idle" };

function readScreen(raw) {
  const all = raw.split("\n").slice(-800);
  let prompt = null;
  let recap = null;
  for (const l of all) {
    const p = /^❯\s+(\S.*)$/.exec(l);
    if (p) prompt = p[1].trim();
    const r = /^※ recap:\s*(.*)$/.exec(l);
    if (r) recap = r[1].trim();
  }
  const text = all.join("\n");
  return {
    prompt,
    recap,
    next: recap ? (/\bNext(?: step)?[:,]\s*(.+)$/i.exec(recap)?.[1] ?? null) : null,
    mentions: [...new Set([...text.matchAll(/github\.com\/[\w.-]+\/([\w.-]+)\/pull\/(\d+)/g)].map((m) => `${m[1]}#${m[2]}`))],
    numbers: [...new Set([...text.matchAll(/#(\d{2,6})\b/g)].map((m) => Number(m[1])))],
    hay: all.filter((l) => /\S/.test(l)).slice(-300).join(" ").toLowerCase().slice(-30000),
  };
}

export async function loadAgents() {
  const { stdout } = await run(REX_BIN, ["do", AGENTS_LUA], { timeout: 8000 });
  const agents = JSON.parse(stdout || "[]") ?? [];
  return limit(agents, 8, async (a) => {
    const branch = a.cwd ? (await git(a.cwd, "rev-parse", "--abbrev-ref", "HEAD")) || null : null;
    const ticket = ticketOf(a.title) || ticketOf(branch);
    const screen = await run(REX_BIN, ["block", "capture", "-s", a.session_id, "-b", a.block_id, "--unwrap", "--trim"], { timeout: 5000, maxBuffer: 256 << 20 })
      .then(({ stdout }) => readScreen(stdout))
      .catch(() => null);
    return {
      name: a.title || a.session_label || a.app,
      app: a.app,
      state: REX_STATE[a.state] ?? a.state,
      unread: a.state === "done",
      message: a.msg || "",
      at: a.updated_at ? Date.parse(a.updated_at) : 0,
      place: a.session_label || "Rex",
      sessionId: a.session_id,
      windowId: a.window_id,
      blockId: a.block_id,
      cwd: a.cwd,
      branch,
      ticket,
      screen,
    };
  });
}

const b64 = (s) => Buffer.from(s.replace(/[\x00-\x1f\x7f-\x9f]/g, " ").slice(0, 180)).toString("base64");

export const osc = (pairs) => `\x1b]7501;${pairs.join(":")}\x1b\\`;

export function statusReports({ tickets }) {
  const top = tickets[0];
  const n = (tone) => tickets.filter((t) => t.tone === tone).length;
  const root = !top
    ? ["state=idle"]
    : top.tone === "you"
      ? ["state=blocked", "kind=question", `msg=${b64(`${n("you")} need you · ${top.key}: ${top.next}`)}`]
      : top.tone === "broken"
        ? ["state=error", `msg=${b64(`${n("broken")} broken · ${top.key}: ${top.next}`)}`]
        : top.tone === "ready"
          ? ["state=done", `msg=${b64(`${n("ready")} ready to merge · ${top.key}: ${top.next}`)}`]
          : top.tone === "busy"
            ? ["state=working", `msg=${b64(`${n("busy")} in progress`)}`]
            : ["state=idle", `msg=${b64(`${tickets.length} tickets, nothing needs you`)}`];
  let seq = osc(["state=clear"]) + osc(["app=rex-nest", `title=${b64("Nest")}`, ...root]);
  const STATE = { you: "state=blocked:kind=question", broken: "state=error", ready: "state=done", busy: "state=working" };
  for (const t of tickets.slice(0, 40)) {
    seq += osc([`id=${t.key}`, STATE[t.tone] ?? "state=idle", `title=${b64(t.key)}`, `msg=${b64(t.next)}`]);
  }
  return seq;
}
