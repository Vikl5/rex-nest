import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { TICKET_RE } from "./config.js";

export const run = promisify(execFile);

export async function limit(items, n, fn) {
  const out = new Array(items.length);
  let i = 0;
  await Promise.all(
    Array.from({ length: Math.min(n, items.length) }, async () => {
      while (i < items.length) {
        const k = i++;
        out[k] = await fn(items[k]);
      }
    }),
  );
  return out;
}

export const git = async (dir, ...a) => {
  try {
    return (await run("git", ["-C", dir, ...a], { timeout: 5000 })).stdout.trim();
  } catch {
    return null;
  }
};

export const humanize = (branch) => {
  const s = branch.replace(/^[\w]+\//, "").replace(TICKET_RE, "").replace(/[-_]+/g, " ").trim();
  return s ? s[0].toUpperCase() + s.slice(1) : "";
};
