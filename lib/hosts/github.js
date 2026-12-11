import { DAY, ticketOf } from "../config.js";
import { limit, run } from "../util.js";

const PR_FIELDS = `
  ... on PullRequest {
    number title url state isDraft headRefName baseRefName mergedAt updatedAt body
    repository { name nameWithOwner defaultBranchRef { name } }
    reviewDecision mergeable mergeStateStatus
    reviewThreads(first: 100) { nodes { isResolved } }
    commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
  }`;

const MERGED_FIELDS = `
  ... on PullRequest {
    number title url state isDraft headRefName baseRefName mergedAt updatedAt
    repository { name nameWithOwner defaultBranchRef { name } }
  }`;

const REVIEW_FIELDS = `
  ... on PullRequest {
    number url title createdAt isDraft additions deletions changedFiles reviewDecision
    repository { name } author { login }
    commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
  }`;

// GitHub returns at most 100 results per page, and search stops at 1,000.
const PAGE = 100;
const MAX_PAGES = 10;

// Every result of a GitHub search, a page at a time.
async function search(q, fields) {
  const query = `query($q: String!, $after: String) {
    s: search(query: $q, type: ISSUE, first: ${PAGE}, after: $after) { pageInfo { hasNextPage endCursor } nodes { ${fields} } }
  }`;
  const nodes = [];
  let after = null;
  for (let page = 0; page < MAX_PAGES; page++) {
    const args = ["api", "graphql", "-f", `query=${query}`, "-f", `q=${q}`, ...(after ? ["-f", `after=${after}`] : [])];
    const call = () => run("gh", args, { timeout: 20000, maxBuffer: 20 * 1024 * 1024 });
    const { stdout } = await call().catch(() => call());
    const s = JSON.parse(stdout).data.s;
    nodes.push(...s.nodes.filter((n) => n?.number));
    if (!s.pageInfo.hasNextPage) break;
    after = s.pageInfo.endCursor;
  }
  return nodes;
}

async function pullRequests() {
  const since = new Date(Date.now() - 60 * DAY).toISOString().slice(0, 10);
  const [open, merged, review] = await Promise.all([
    search("is:pr author:@me is:open archived:false", PR_FIELDS),
    search(`is:pr author:@me is:merged merged:>=${since} sort:updated-desc`, MERGED_FIELDS),
    search("is:pr is:open review-requested:@me archived:false", REVIEW_FIELDS),
  ]);
  const data = { open: { nodes: open }, merged: { nodes: merged }, review: { nodes: review } };
  const unique = new Map([...data.open.nodes, ...data.merged.nodes].filter((p) => p?.number).map((p) => [p.url, p]));
  const prs = [...unique.values()].map((p) => ({
    repo: p.repository.name,
    full: p.repository.nameWithOwner,
    number: p.number,
    title: p.title,
    url: p.url,
    state: p.state,
    draft: p.isDraft,
    head: p.headRefName,
    base: p.baseRefName,
    defaultBranch: p.repository.defaultBranchRef?.name,
    mergedAt: p.mergedAt ? Date.parse(p.mergedAt) : 0,
    updatedAt: Date.parse(p.updatedAt),
    body: p.body ?? "",
    review: p.reviewDecision ?? null,
    mergeable: p.mergeable,
    mergeState: p.mergeStateStatus,
    ci: p.commits?.nodes[0]?.commit.statusCheckRollup?.state ?? null,
    openThreads: p.reviewThreads?.nodes.filter((t) => !t.isResolved).length ?? 0,
    ticket: ticketOf(p.title) || ticketOf(p.headRefName),
  }));
  const reviewRequests = data.review.nodes.filter((n) => n?.number).map((r) => ({
    repo: r.repository.name,
    number: r.number,
    url: r.url,
    title: r.title,
    author: r.author?.login ?? null,
    createdAt: Date.parse(r.createdAt),
    draft: r.isDraft,
    additions: r.additions ?? 0,
    deletions: r.deletions ?? 0,
    changedFiles: r.changedFiles ?? null,
    review: r.reviewDecision ?? null,
    ci: r.commits?.nodes[0]?.commit.statusCheckRollup?.state ?? null,
  }));
  return { prs, reviewRequests };
}

const DEP_RE =
  /(?:depends on|depend on|requires|blocked by|merge after|after|needs)\s*:?\s*((?:(?:https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/\d+|[\w.-]+\/[\w.-]+#\d+|[\w.-]+#\d+|#\d+)[\s,and&]*)+)/gi;

const REF_RE = /https:\/\/github\.com\/([\w.-]+)\/([\w.-]+)\/pull\/(\d+)|(?:([\w.-]+)\/)?([\w.-]+)?#(\d+)/g;

function dependencies(pr, all) {
  const deps = [];
  for (const m of pr.body.matchAll(DEP_RE)) {
    for (const r of m[1].matchAll(REF_RE)) {
      const repo = r[2] || r[5] || pr.repo;
      const number = Number(r[3] || r[6]);
      if (repo === pr.repo && number === pr.number) continue;
      deps.push({ owner: r[1] || r[4] || pr.full.split("/")[0], repo, number });
    }
  }
  if (pr.base && pr.defaultBranch && pr.base !== pr.defaultBranch) {
    const parent = all.find((p) => p.repo === pr.repo && p.head === pr.base);
    deps.push(parent ? { repo: parent.repo, number: parent.number } : { repo: pr.repo, branch: pr.base });
  }
  const seen = new Set();
  return deps
    .filter((d) => {
      const k = `${d.repo}#${d.number ?? d.branch}`;
      return seen.has(k) ? false : seen.add(k);
    })
    .map((d) => {
      const known = d.number && all.find((p) => p.repo === d.repo && p.number === d.number);
      return { ...d, merged: known ? known.state === "MERGED" : null };
    });
}

async function resolveDeps(deps) {
  await limit(deps, 6, async (d) => {
    try {
      const { stdout } = await run("gh", ["pr", "view", String(d.number), "-R", `${d.owner}/${d.repo}`, "--json", "state"], {
        timeout: 8000,
      });
      d.merged = JSON.parse(stdout).state === "MERGED";
    } catch {}
  });
}

const mentions = (text) => [...text.matchAll(/github\.com\/[\w.-]+\/([\w.-]+)\/pull\/(\d+)/g)].map((m) => `${m[1]}#${m[2]}`);

async function check() {
  try {
    const { stdout } = await run("gh", ["api", "user", "--jq", ".login"], { timeout: 10000 });
    return { ok: true, text: `signed in as ${stdout.trim()}` };
  } catch (e) {
    if (e.code === "ENOENT") return { ok: false, text: "gh not installed" };
    return { ok: false, text: "run gh auth login" };
  }
}

export default function github() {
  return { name: "GitHub", pullRequests, dependencies, resolveDeps, mentions, check };
}

github.label = "GitHub";
github.matches = (remote) => /github\.com[:/]/.test(remote);
github.about = "Pull requests come from the GitHub CLI (gh). Sign in once with gh auth login.";
github.fields = [];
