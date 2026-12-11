import { existsSync, readFileSync } from "node:fs";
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

export const SETUP = args.includes("--setup");

export const FILTER = args.find((a) => /^[A-Za-z]+-\d+$/.test(a))?.toUpperCase();

export const HERE = dirname(fileURLToPath(import.meta.url));

export const expand = (p) => (typeof p === "string" && p.startsWith("~") ? join(homedir(), p.slice(1)) : p);

export const readJSON = (p) => {
  try {
    return JSON.parse(readFileSync(p, "utf8"));
  } catch {
    return {};
  }
};

export const CONFIG_DIR = join(process.env.XDG_CONFIG_HOME || join(homedir(), ".config"), "rex-nest");

export const CONFIG_FILE = join(CONFIG_DIR, "config.json");

// Secrets such as JIRA_API_TOKEN, as `export KEY='value'` lines so a shell can source it too.
// Variables already in the environment win over the file.
export const ENV_FILE = join(CONFIG_DIR, "env");

export function readEnvFile(path = ENV_FILE) {
  const out = {};
  let text = "";
  try {
    text = readFileSync(path, "utf8");
  } catch {
    return out;
  }
  for (const line of text.split("\n")) {
    const m = /^\s*(?:export\s+)?([A-Za-z_]\w*)=(.*)$/.exec(line);
    if (!m) continue;
    let v = m[2].trim();
    if (/^'.*'$/.test(v)) v = v.slice(1, -1).replaceAll(`'\\''`, "'");
    else if (/^".*"$/.test(v)) v = v.slice(1, -1).replace(/\\(["\\$`])/g, "$1");
    out[m[1]] = v;
  }
  return out;
}

for (const [k, v] of Object.entries(readEnvFile())) process.env[k] ??= v;

export const HAS_CONFIG = existsSync(CONFIG_FILE) || Boolean(process.env.REX_NEST_CONFIG);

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

