const PAGE = 100;
const MAX_PAGES = 20;

const CATEGORY = { new: "todo", indeterminate: "doing", done: "done" };
const categoryOf = (status) => CATEGORY[status?.statusCategory?.key] ?? "todo";

const blockers = (links) =>
  (links ?? []).filter((l) => l.inwardIssue && /block/i.test(l.type?.name ?? "")).map((l) => l.inwardIssue);

export default function jira(settings, env = process.env) {
  const base = String(settings.url || env.JIRA_BASE_URL || "").replace(/\/+$/, "");
  const { JIRA_EMAIL: email, JIRA_API_TOKEN: token } = env;

  async function api(path, body) {
    const res = await fetch(`${base}/rest/api/3/${path}`, {
      method: body ? "POST" : "GET",
      headers: {
        Authorization: `Basic ${Buffer.from(`${email}:${token}`).toString("base64")}`,
        "Content-Type": "application/json",
        Accept: "application/json",
      },
      body: body && JSON.stringify(body),
      signal: AbortSignal.timeout(10000),
    });
    if (!res.ok) throw new Error(`Jira ${res.status}`);
    return res.json();
  }

  // Every issue the JQL matches. Jira returns at most 100 per page and a
  // nextPageToken while more remain.
  async function search(jql, fields) {
    const issues = [];
    let nextPageToken;
    for (let page = 0; page < MAX_PAGES; page++) {
      const body = await api("search/jql", { jql, fields, maxResults: PAGE, nextPageToken });
      issues.push(...(body.issues ?? []));
      nextPageToken = body.nextPageToken;
      if (body.isLast === true || !nextPageToken) break;
    }
    return issues;
  }

  return {
    name: "Jira",
    setup: !base
      ? "add your Jira site in the board's Setup view (4)"
      : !email || !token
        ? "add your Jira email and API token in the board's Setup view (4)"
        : null,
    url: (key) => (base ? `${base}/browse/${key}` : null),

    async check() {
      if (!base || !email || !token) return { ok: false, text: "fill in the fields" };
      try {
        const me = await api("myself");
        const projects = await api("project/search?maxResults=50&orderBy=-lastIssueUpdatedTime").then((r) => r.values.map((p) => p.key)).catch(() => []);
        return { ok: true, text: `signed in as ${me.displayName}`, projects };
      } catch (e) {
        const code = /\d{3}/.exec(e.message)?.[0];
        return { ok: false, text: code === "401" || code === "403" ? "wrong email or token" : code === "404" ? "no Jira site there" : `can't reach it (${e.cause?.code ?? e.message})` };
      }
    },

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

jira.label = "Jira Cloud";
jira.about = "Ticket status, blocking links and epics come from Jira Cloud's REST API.";
jira.fields = [
  { key: "url", label: "Site URL", placeholder: "https://example.atlassian.net", help: "Your Jira Cloud site." },
  { key: "JIRA_EMAIL", env: true, label: "Email", placeholder: "you@example.com", help: "The email you sign in to Jira with." },
  {
    key: "JIRA_API_TOKEN",
    env: true,
    secret: true,
    label: "API token",
    placeholder: "paste a token",
    help: "Create one at https://id.atlassian.com/manage-profile/security/api-tokens",
  },
];
