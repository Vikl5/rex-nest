import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const args = process.argv.slice(2);

export const SHOW_ALL = args.includes("--all") || args.includes("-a");

export const WATCH = args.includes("--watch") || args.includes("-w");

export const WATCH_SECS = Number(args[args.indexOf("--watch") + 1] || args[args.indexOf("-w") + 1]) || 60;

export const JSON_OUT = args.includes("--json");

export const BOARD = args.includes("--board") || args.includes("-b");

export const DEMO = args.includes("--demo");

export const FILTER = args.find((a) => /^[A-Za-z]+-\d+$/.test(a))?.toUpperCase();

export const HERE = dirname(fileURLToPath(import.meta.url));

const expand = (p) => (typeof p === "string" && p.startsWith("~") ? join(homedir(), p.slice(1)) : p);

const readJSON = (p) => {
  try {
    return JSON.parse(readFileSync(p, "utf8"));
  } catch {
    return {};
  }
};

export const CONFIG_FILE = join(process.env.XDG_CONFIG_HOME || join(homedir(), ".config"), "rex-nest", "config.json");

export const CONFIG = { ...readJSON(CONFIG_FILE), ...(process.env.REX_NEST_CONFIG ? JSON.parse(process.env.REX_NEST_CONFIG) : {}) };

export const CACHE_DIR = join(process.env.XDG_CACHE_HOME || join(homedir(), ".cache"), "rex-nest");

const listOf = (v) => (Array.isArray(v) ? v : String(v ?? "").split(",")).map((p) => String(p).trim().toUpperCase()).filter(Boolean);

const PROJECTS = listOf(CONFIG.projects ?? process.env.REX_NEST_PROJECTS);

const NOT_TICKETS = new Set(["UTF", "SHA", "ISO", "RFC", "HTTP", "TLS", "SSL", "CVE", "GPT", "MD", "ES", "IPV"]);

export const TICKET_RE = PROJECTS.length
  ? new RegExp(`(?<![A-Za-z0-9])(${PROJECTS.join("|")})-(\\d+)`, "i")
  : /(?<![A-Za-z0-9])([A-Z][A-Z0-9]{1,9})-(\d+)(?!\d)/;

export const WT_ROOT = expand(CONFIG.worktrees ?? process.env.REX_NEST_WORKTREES) || null;

export const DAY = 86_400_000;

export const STALE_WORKTREE = 7 * DAY;

export const STALE_AGENT = 3 * DAY;

export const RECENT_MERGE = 3 * DAY;

export const ticketOf = (s) => {
  const m = s && TICKET_RE.exec(s);
  return m && !NOT_TICKETS.has(m[1].toUpperCase()) ? `${m[1].toUpperCase()}-${m[2]}` : null;
};

export const JIRA_BASE = String(CONFIG.jira?.url || process.env.JIRA_BASE_URL || "").replace(/\/+$/, "");

export const jiraUrl = (key) => (JIRA_BASE ? `${JIRA_BASE}/browse/${key}` : null);
