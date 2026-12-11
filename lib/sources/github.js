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

export async function loadPRs() {
  const since = new Date(Date.now() - 60 * DAY).toISOString().slice(0, 10);
  const query = `query($open: String!, $merged: String!, $review: String!) {
    open: search(query: $open, type: ISSUE, first: 100) { nodes { ${PR_FIELDS} } }
    merged: search(query: $merged, type: ISSUE, first: 100) { nodes { ${MERGED_FIELDS} } }
    review: search(query: $review, type: ISSUE, first: 50) { issueCount nodes { ... on PullRequest { number url title createdAt isDraft additions deletions changedFiles reviewDecision repository { name } author { login } commits(last: 1) { nodes { commit { statusCheckRollup { state } } } } } } }
  }`;
  const call = () => run(
    "gh",
    [
      "api", "graphql",
      "-f", `query=${query}`,
      "-f", "open=is:pr author:@me is:open archived:false",
      "-f", `merged=is:pr author:@me is:merged merged:>=${since} sort:updated-desc`,
      "-f", "review=is:pr is:open review-requested:@me archived:false",
    ],
    { timeout: 20000, maxBuffer: 20 * 1024 * 1024 },
  );
  const { stdout } = await call().catch(() => call());
  const data = JSON.parse(stdout).data;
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
  return { prs, reviewRequests: data.review.nodes.filter((n) => n?.number) };
}

const DEP_RE =
  /(?:depends on|depend on|requires|blocked by|merge after|after|needs)\s*:?\s*((?:(?:https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/\d+|[\w.-]+\/[\w.-]+#\d+|[\w.-]+#\d+|#\d+)[\s,and&]*)+)/gi;

const REF_RE = /https:\/\/github\.com\/([\w.-]+)\/([\w.-]+)\/pull\/(\d+)|(?:([\w.-]+)\/)?([\w.-]+)?#(\d+)/g;

export function dependencies(pr, all) {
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

export async function resolveUnknownDeps(tickets) {
  const unknown = tickets.flatMap((t) => t.prs.flatMap((p) => p.deps.filter((d) => d.number && d.merged === null)));
  await limit(unknown, 6, async (d) => {
    try {
      const { stdout } = await run("gh", ["pr", "view", String(d.number), "-R", `${d.owner}/${d.repo}`, "--json", "state"], {
        timeout: 8000,
      });
      d.merged = JSON.parse(stdout).state === "MERGED";
    } catch {}
  });
}
