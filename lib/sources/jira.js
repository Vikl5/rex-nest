import { JIRA_BASE } from "../config.js";
import { c } from "../tones.js";

async function jiraSearch(jql, fields) {
  const { JIRA_EMAIL: email, JIRA_API_TOKEN: token } = process.env;
  if (!JIRA_BASE || !email || !token) return null;
  const res = await fetch(`${JIRA_BASE}/rest/api/3/search/jql`, {
    method: "POST",
    headers: {
      Authorization: `Basic ${Buffer.from(`${email}:${token}`).toString("base64")}`,
      "Content-Type": "application/json",
      Accept: "application/json",
    },
    body: JSON.stringify({ jql, fields, maxResults: 100 }),
    signal: AbortSignal.timeout(10000),
  });
  if (!res.ok) throw new Error(`Jira ${res.status}`);
  return (await res.json()).issues ?? [];
}

function statusBucket(name = "", category = "") {
  const n = name.toLowerCase();
  if (category === "done") return "done";
  if (n.includes("test")) return "test";
  if (n.includes("review")) return "review";
  if (category === "indeterminate") return "progress";
  return "todo";
}

const linkKeys = (links, dir) =>
  (links ?? [])
    .filter((l) => (dir === "in" ? l.inwardIssue : l.outwardIssue) && /block/i.test(l.type?.name ?? ""))
    .map((l) => (dir === "in" ? l.inwardIssue : l.outwardIssue));

export async function loadJira(keys) {
  if (keys.length === 0) return null;
  const issues = await jiraSearch(`key in (${keys.join(",")})`, ["summary", "status", "issuelinks", "parent", "issuetype"]);
  if (!issues) return null;
  const out = new Map();
  for (const i of issues) {
    const blockedBy = linkKeys(i.fields.issuelinks, "in")
      .map((b) => ({ key: b.key, status: b.fields?.status?.name, done: b.fields?.status?.statusCategory?.key === "done" }))
      .filter((b) => !b.done);
    out.set(i.key, {
      summary: i.fields.summary,
      status: i.fields.status?.name,
      category: i.fields.status?.statusCategory?.key,
      isEpic: /epic/i.test(i.fields.issuetype?.name ?? ""),
      parent: i.fields.parent?.key ?? null,
      blockedBy,
    });
  }
  return out;
}

export async function loadEpics(epicKeys) {
  if (!epicKeys.length) return [];
  const [epics, ...perEpic] = await Promise.all([
    jiraSearch(`key in (${epicKeys.join(",")})`, ["summary", "status"]),
    ...epicKeys.map((k) => jiraSearch(`parent = ${k} ORDER BY key ASC`, ["summary", "status", "issuelinks", "parent"])),
  ]);
  const children = perEpic.flat().filter(Boolean);
  return (epics ?? []).map((e) => {
    const kids = (children ?? []).filter((c) => c.fields.parent?.key === e.key);
    const keys = new Set(kids.map((c) => c.key));
    return {
      key: e.key,
      summary: e.fields.summary,
      status: e.fields.status?.name,
      children: kids.map((c) => ({
        key: c.key,
        summary: c.fields.summary,
        status: c.fields.status?.name,
        bucket: statusBucket(c.fields.status?.name, c.fields.status?.statusCategory?.key),
        blockedBy: linkKeys(c.fields.issuelinks, "in").map((b) => b.key).filter((k) => keys.has(k)),
      })),
    };
  });
}
