const PAGE = 100;
const MAX_PAGES = 20;

const CATEGORY = { new: "todo", indeterminate: "doing", done: "done" };
const categoryOf = (status) => CATEGORY[status?.statusCategory?.key] ?? "todo";

const blockers = (links) =>
  (links ?? []).filter((l) => l.inwardIssue && /block/i.test(l.type?.name ?? "")).map((l) => l.inwardIssue);

export default function jira(settings) {
  const base = String(settings.url || process.env.JIRA_BASE_URL || "").replace(/\/+$/, "");
  const { JIRA_EMAIL: email, JIRA_API_TOKEN: token } = process.env;

  // Every issue the JQL matches. Jira returns at most 100 per page and a
  // nextPageToken while more remain.
  async function search(jql, fields) {
    const issues = [];
    let nextPageToken;
    for (let page = 0; page < MAX_PAGES; page++) {
      const res = await fetch(`${base}/rest/api/3/search/jql`, {
        method: "POST",
        headers: {
          Authorization: `Basic ${Buffer.from(`${email}:${token}`).toString("base64")}`,
          "Content-Type": "application/json",
          Accept: "application/json",
        },
        body: JSON.stringify({ jql, fields, maxResults: PAGE, nextPageToken }),
        signal: AbortSignal.timeout(10000),
      });
      if (!res.ok) throw new Error(`Jira ${res.status}`);
      const body = await res.json();
      issues.push(...(body.issues ?? []));
      nextPageToken = body.nextPageToken;
      if (body.isLast === true || !nextPageToken) break;
    }
    return issues;
  }

  return {
    name: "Jira",
    setup: !base
      ? "set tracker.url in the config"
      : !email || !token
        ? "set JIRA_EMAIL and JIRA_API_TOKEN in the environment"
        : null,
    url: (key) => (base ? `${base}/browse/${key}` : null),

    async issues(keys) {
      const out = new Map();
      if (!keys.length) return out;
      for (const i of await search(`key in (${keys.join(",")})`, ["summary", "status", "issuelinks", "parent", "issuetype"])) {
        out.set(i.key, {
          title: i.fields.summary,
          status: i.fields.status?.name,
          category: categoryOf(i.fields.status),
          isEpic: /epic/i.test(i.fields.issuetype?.name ?? ""),
          parent: i.fields.parent?.key ?? null,
          blockedBy: blockers(i.fields.issuelinks)
            .filter((b) => categoryOf(b.fields?.status) !== "done")
            .map((b) => ({ key: b.key, status: b.fields?.status?.name })),
        });
      }
      return out;
    },

    async epics(keys) {
      if (!keys.length) return [];
      const [epics, ...perEpic] = await Promise.all([
        search(`key in (${keys.join(",")})`, ["summary", "status"]),
        ...keys.map((k) => search(`parent = ${k} ORDER BY key ASC`, ["summary", "status", "issuelinks", "parent"])),
      ]);
      const children = perEpic.flat();
      return epics.map((e) => {
        const kids = children.filter((c) => c.fields.parent?.key === e.key);
        const inEpic = new Set(kids.map((c) => c.key));
        return {
          key: e.key,
          title: e.fields.summary,
          status: e.fields.status?.name,
          children: kids.map((c) => ({
            key: c.key,
            title: c.fields.summary,
            status: c.fields.status?.name,
            category: categoryOf(c.fields.status),
            blockedBy: blockers(c.fields.issuelinks).map((b) => b.key).filter((k) => inEpic.has(k)),
          })),
        };
      });
    },
  };
}
