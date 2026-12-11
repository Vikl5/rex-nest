import { readdir, stat } from "node:fs/promises";
import { join } from "node:path";
import { WT_ROOT, ticketOf } from "../config.js";
import { git, limit } from "../util.js";

export async function loadWorktrees() {
  if (!WT_ROOT) return [];
  const repos = await readdir(WT_ROOT).catch(() => []);
  const dirs = [];
  for (const repo of repos) {
    const subs = await readdir(join(WT_ROOT, repo)).catch(() => []);
    for (const sub of subs) dirs.push({ repo, path: join(WT_ROOT, repo, sub) });
  }
  const rows = await limit(dirs, 16, async ({ repo, path }) => {
    const branch = await git(path, "rev-parse", "--abbrev-ref", "HEAD");
    if (!branch || branch === "HEAD") return null;
    const [last, remote, dirty, ahead] = await Promise.all([
      git(path, "log", "-1", "--format=%ct"),
      git(path, "remote", "get-url", "origin"),
      git(path, "status", "--porcelain"),
      git(path, "rev-list", "--count", "@{upstream}..HEAD"),
    ]);
    const mtime = (await stat(path).catch(() => null))?.mtimeMs ?? 0;
    return {
      repo,
      path,
      branch,
      ticket: ticketOf(branch),
      host: remote?.includes("github.com") ? "github" : remote?.includes("bitbucket") ? "bitbucket" : "other",
      lastCommit: Number(last) * 1000 || 0,
      touched: Number(last) * 1000 || mtime,
      dirty: dirty ? dirty.split("\n").length : 0,
      unpushed: ahead === null ? null : Number(ahead),
    };
  });
  return rows.filter(Boolean);
}
