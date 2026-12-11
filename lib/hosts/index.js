import { CONFIG } from "../config.js";
import github from "./github.js";

// A git host adapter is a function that takes the `git` settings from the config and
// returns { name, pullRequests, dependencies, resolveDeps, mentions, check }.
//
//   pullRequests()          → { prs, reviewRequests }: your open PRs, PRs merged in the
//                              last 60 days, and open PRs waiting for your review.
//   dependencies(pr, all)   → the PRs or branches `pr` has to wait for, each
//                              { repo, number?, branch?, owner?, merged: true | false | null }.
//   resolveDeps(deps)       → looks up the deps whose `merged` is still null and sets it.
//   mentions(text)          → "repo#123" for every PR link in an agent's screen text.
//   check()                 → { ok, text } for the setup screen, e.g. who you're signed in as.
//
// A PR is { repo, full, number, title, url, state, draft, head, base, defaultBranch,
// mergedAt, updatedAt, body, review, mergeable, mergeState, ci, openThreads, ticket }.
// The enums follow GitHub's names, which the model reads: state OPEN | MERGED | CLOSED,
// review APPROVED | CHANGES_REQUESTED | REVIEW_REQUIRED | null, mergeable CONFLICTING | ...,
// ci SUCCESS | FAILURE | ERROR | PENDING | EXPECTED | null. Map other hosts onto them.
//
// A review request is { repo, number, url, title, author, createdAt, draft, additions,
// deletions, changedFiles, review, ci }.
//
// The function also carries what the setup screen needs: `label`, `about`, `fields`
// (as for trackers) and `matches(remoteUrl)`, which tells worktrees on this host apart.
export const HOSTS = { github };

// Remotes on hosts without an adapter yet, so the board can say their PRs aren't tracked.
const KNOWN = { github: "GitHub", gitlab: "GitLab", bitbucket: "Bitbucket" };

const settings = CONFIG.git === null || CONFIG.git?.type === "none" ? null : { type: "github", ...CONFIG.git };
const make = settings && HOSTS[settings.type];

export const host = make ? { type: settings.type, ...make(settings) } : null;

export const hostError = settings && !make ? `unknown git host "${settings.type}"; supported: ${Object.keys(HOSTS).join(", ")}` : null;

export function hostOf(remote) {
  if (!remote) return "other";
  const adapter = Object.entries(HOSTS).find(([, h]) => h.matches(remote));
  if (adapter) return adapter[0];
  return Object.keys(KNOWN).find((k) => remote.includes(k)) ?? "other";
}

export const hostName = (type) => HOSTS[type]?.label ?? KNOWN[type] ?? type;
