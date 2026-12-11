import { CONFIG } from "../config.js";
import jira from "./jira.js";

// A tracker adapter is a function that takes the `tracker` settings (and the environment)
// and returns { name, setup, url, issues, epics, check }. It also carries what the setup
// screen needs: `label`, `about` and `fields`, each field { key, label, placeholder, help }
// plus `env: true` for values kept in the env file and `secret: true` to hide them.
export const TRACKERS = { jira };
const PHASES = ["todo", "progress", "review", "test", "waiting", "done"];
const DEFAULT_STATUSES = { test: "test", review: "review", customer: "waiting", waiting: "waiting" };

const settings = CONFIG.tracker ?? (CONFIG.jira || process.env.JIRA_BASE_URL ? { type: "jira", ...CONFIG.jira } : null);
const make = settings && TRACKERS[settings.type];
const statuses = Object.entries({ ...settings?.statuses, ...DEFAULT_STATUSES, ...settings?.statuses }).map(([name, phase]) => [name.toLowerCase(), phase]);
const badPhases = statuses.filter(([, phase]) => !PHASES.includes(phase)).map(([name, phase]) => `"${name}": "${phase}"`);

export const tracker = make ? make(settings) : null;

export const trackerError = !settings
  ? null
  : !make
    ? `unknown tracker "${settings.type}"; supported: ${Object.keys(TRACKERS).join(", ")}`
    : badPhases.length
      ? `tracker.statuses: ${badPhases.join(", ")}; phases are ${PHASES.join(", ")}`
      : null;

export function phaseOf(status = "", category = "todo") {
  if (category === "done") return "done";
  const name = status.toLowerCase();
  const hit = statuses.find(([match]) => name.includes(match));
  if (hit && PHASES.includes(hit[1])) return hit[1];
  return category === "doing" ? "progress" : "todo";
}
