import { execFileSync } from "node:child_process";
import { readdirSync, statSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { CONFIG, CONFIG_FILE, DEMO, ENV_FILE, HAS_CONFIG, SETUP, expand, readJSON, ticketOf } from "../config.js";
import { HOSTS, hostName, hostOf } from "../hosts/index.js";
import { saveSettings } from "../settings.js";
import { TRACKERS } from "../trackers/index.js";
import { S, fit, len } from "./term.js";

const VIEW_CHOICES = [["agents", "Agents"], ["board", "Board"], ["graph", "Dependencies"]];
const KEY_RE = /^[A-Z][A-Z0-9]{1,9}$/;
const tilde = (p) => (p.startsWith(homedir()) ? `~${p.slice(homedir().length)}` : p);
const listOf = (v) => (Array.isArray(v) ? v : String(v ?? "").split(",")).map((p) => String(p).trim().toUpperCase()).filter(Boolean);

const adapters = { git: HOSTS, tracker: TRACKERS };

// The form starts from the config in effect, so opening setup again shows what you have.
// Demo mode shows made-up settings, never yours, so screenshots stay fictional.
const DEMO_CONFIG = { git: { type: "github" }, tracker: { type: "jira", url: "https://example.atlassian.net" }, projects: ["SHOP"], worktrees: "~/worktrees" };

function initialForm() {
  const config = DEMO ? DEMO_CONFIG : CONFIG;
  const env = DEMO ? { JIRA_EMAIL: "ada@example.com" } : process.env;
  const tracker = config.tracker ?? (config.jira ? { type: "jira", ...config.jira } : null);
  const git = config.git === null || config.git?.type === "none" ? null : { type: "github", ...config.git };
  const form = {
    git: git?.type ?? "none",
    tracker: tracker?.type ?? "none",
    values: {},
    touched: new Set(),
    projects: listOf(config.projects).join(", "),
    worktrees: config.worktrees ?? "",
    view: VIEW_CHOICES.some(([k]) => k === config.view) ? config.view : "agents",
    refresh: String(config.refresh ?? 30),
  };
  const current = { git, tracker };
  for (const [scope, list] of Object.entries(adapters)) {
    for (const [type, adapter] of Object.entries(list)) {
      for (const f of adapter.fields ?? []) {
        const id = `${scope}:${type}:${f.key}`;
        form.values[id] = f.env ? (env[f.key] ?? "") : current[scope]?.type === type ? String(current[scope][f.key] ?? "") : "";
      }
    }
  }
  return form;
}

const settingsOf = (form, scope) => {
  const type = form[scope];
  const out = { type };
  for (const f of adapters[scope][type]?.fields ?? []) if (!f.env) out[f.key] = form.values[`${scope}:${type}:${f.key}`].trim();
  return out;
};

const envOf = (form, scope) => {
  const type = form[scope];
  const out = {};
  for (const f of adapters[scope][type]?.fields ?? []) if (f.env) out[f.key] = form.values[`${scope}:${type}:${f.key}`].trim();
  return out;
};

function rowsOf(form) {
  const rows = [];
  const fieldRows = (scope) => {
    const type = form[scope];
    for (const f of adapters[scope][type]?.fields ?? []) {
      rows.push({ id: `${scope}:${type}:${f.key}`, label: f.label, kind: "text", indent: true, secret: f.secret, placeholder: f.placeholder ?? "", field: f });
    }
  };
  rows.push({ id: "git", label: "Git host", kind: "choice", options: [...Object.entries(HOSTS).map(([k, h]) => [k, h.label]), ["none", "None"]] });
  fieldRows("git");
  rows.push({ id: "tracker", label: "Issue tracker", kind: "choice", gap: true, options: [...Object.entries(TRACKERS).map(([k, t]) => [k, t.label]), ["none", "None"]] });
  fieldRows("tracker");
  rows.push({ id: "projects", label: "Ticket prefixes", kind: "text", gap: true, placeholder: "any KEY-123" });
  rows.push({ id: "worktrees", label: "Worktrees folder", kind: "text", placeholder: "none" });
  rows.push({ id: "view", label: "First view", kind: "choice", gap: true, options: VIEW_CHOICES });
  rows.push({ id: "refresh", label: "Refresh every", kind: "text", suffix: " seconds", placeholder: "30" });
  rows.push({ id: "save", label: "", kind: "button", gap: true });
  return rows;
}

const getValue = (form, id) => (id.includes(":") ? form.values[id] : form[id]) ?? "";

function setValue(form, id, v) {
  if (id.includes(":")) form.values[id] = v;
  else form[id] = v;
  form.touched.add(id);
}

const wrap = (text, w) => {
  const out = [];
  let line = "";
  for (const word of text.split(/\s+/)) {
    if (line && len(line) + 1 + len(word) > w) {
      out.push(line);
      line = word;
    } else line = line ? `${line} ${word}` : word;
  }
  if (line) out.push(line);
  return out;
};

const isWorktree = (dir) => Boolean(statSync(join(dir, ".git"), { throwIfNoEntry: false })?.isFile());

// One worktree path per <repo> folder under `root` that holds <branch> worktrees.
function scanRoot(root) {
  let repos = [];
  try {
    repos = readdirSync(root, { withFileTypes: true }).filter((d) => d.isDirectory() && !d.name.startsWith("."));
  } catch {
    return [];
  }
  const out = [];
  for (const d of repos) {
    try {
      const b = readdirSync(join(root, d.name), { withFileTypes: true }).find((b) => b.isDirectory() && isWorktree(join(root, d.name, b.name)));
      if (b) out.push(join(root, d.name, b.name));
    } catch {}
  }
  return out;
}

const remoteOf = (dir) => {
  try {
    return execFileSync("git", ["-C", dir, "remote", "get-url", "origin"], { timeout: 3000, stdio: ["ignore", "pipe", "ignore"] }).toString().trim();
  } catch {
    return null;
  }
};

// Which git hosts your repos live on, as { github: 3, bitbucket: 19 }.
function countHosts(dirs) {
  const hosts = {};
  for (const dir of dirs) {
    const h = hostOf(remoteOf(dir));
    if (h !== "other") hosts[h] = (hosts[h] ?? 0) + 1;
  }
  return hosts;
}

const COMMON_ROOTS = ["~/worktrees", "~/code/worktrees", "~/Code/worktrees", "~/src/worktrees", "~/dev/worktrees", "~/projects/worktrees"];

// The worktrees folder (where your agents work, if that's a worktree, or a common spot) and
// the git hosts of your repos, from the worktrees or else from the folders agents work in.
function findRepos(data) {
  if (DEMO) return { worktrees: { root: "~/worktrees", repos: 4 }, hosts: { github: 4 } };
  const agents = [...(data?.tickets ?? []).flatMap((t) => t.agents), ...(data?.loose ?? [])];
  const votes = new Map();
  for (const a of agents) if (a.cwd && isWorktree(a.cwd)) votes.set(dirname(dirname(a.cwd)), (votes.get(dirname(dirname(a.cwd))) ?? 0) + 1);
  const fromAgents = [...votes].sort((a, b) => b[1] - a[1]).map(([root]) => root);
  for (const root of [...fromAgents, ...COMMON_ROOTS.map(expand)]) {
    const found = scanRoot(root);
    if (found.length) return { worktrees: { root: tilde(root), repos: found.length }, hosts: countHosts(found) };
  }
  return { worktrees: null, hosts: countHosts([...new Set(agents.map((a) => a.cwd).filter(Boolean))]) };
}

// Ticket-key prefixes seen in your branches, PR titles, agent names and worktree folders,
// most used first.
function findKeys(data, worktrees) {
  const count = new Map(Object.entries(data?.prefixes ?? {}));
  if (!count.size) for (const t of data?.tickets ?? []) count.set(t.key.split("-")[0], (count.get(t.key.split("-")[0]) ?? 0) + 1);
  if (worktrees && !DEMO) {
    const root = expand(worktrees.root);
    let repos = [];
    try {
      repos = readdirSync(root, { withFileTypes: true });
    } catch {}
    for (const repo of repos) {
      if (!repo.isDirectory()) continue;
      let branches = [];
      try {
        branches = readdirSync(join(root, repo.name));
      } catch {}
      for (const b of branches) {
        const key = ticketOf(b);
        if (key) count.set(key.split("-")[0], (count.get(key.split("-")[0]) ?? 0) + 1);
      }
    }
  }
  return [...count].sort((a, b) => b[1] - a[1]).slice(0, 6).map(([k]) => k);
}

export function setupScreen(view) {
  const { state } = view;
  const st = {
    form: initialForm(),
    row: 0,
    editing: false,
    draft: "",
    checks: {},
    seq: {},
    checked: false,
    welcome: (!HAS_CONFIG && !DEMO) || (DEMO && SETUP),
    found: { worktrees: undefined, hosts: undefined, keys: undefined },
  };
  state.setup = st;
  if (DEMO && st.welcome) st.form.tracker = "none";
  const rows = () => rowsOf(st.form);
  const current = () => rows()[Math.min(st.row, rows().length - 1)];

  const runCheck = async (name, fn) => {
    const seq = (st.seq[name] = (st.seq[name] ?? 0) + 1);
    st.checks[name] = { ok: "pending", text: "checking…" };
    view.draw();
    let result;
    try {
      result = await fn();
    } catch (e) {
      result = { ok: false, text: String(e.message || e) };
    }
    if (st.seq[name] !== seq) return;
    st.checks[name] = result;
    view.draw();
  };

  function checkWorktrees() {
    const raw = st.form.worktrees.trim();
    if (DEMO) {
      st.checks.worktrees = { ok: null, text: raw ? "not checked in demo mode" : "off" };
      return;
    }
    if (!raw) {
      const guess = expand("~/worktrees");
      try {
        readdirSync(guess);
        st.checks.worktrees = { ok: null, text: "found ~/worktrees" };
      } catch {
        st.checks.worktrees = { ok: null, text: "off" };
      }
      return;
    }
    try {
      const repos = readdirSync(expand(raw), { withFileTypes: true }).filter((d) => d.isDirectory() && !d.name.startsWith("."));
      st.checks.worktrees = { ok: true, text: `${repos.length} repo folder${repos.length === 1 ? "" : "s"}` };
    } catch {
      st.checks.worktrees = { ok: false, text: "folder not found" };
    }
  }

  function checkLocal() {
    checkWorktrees();
    const bad = listOf(st.form.projects).filter((p) => !KEY_RE.test(p));
    const known = st.checks.tracker?.projects ?? [];
    st.checks.projects = bad.length
      ? { ok: false, text: `not a prefix: ${bad.join(", ")}` }
      : known.length
        ? { ok: null, text: `${TRACKERS[st.form.tracker]?.label ?? "Tracker"} projects: ${known.join(", ")}` }
        : { ok: null, text: "" };
    const n = Number(st.form.refresh);
    st.checks.refresh = Number.isInteger(n) && n >= 5 ? { ok: null, text: "" } : { ok: false, text: "5 or more" };
  }

  function check(which = ["git", "tracker"]) {
    checkLocal();
    for (const scope of which) {
      const type = st.form[scope];
      const make = adapters[scope][type];
      if (!make) {
        const elsewhere = scope === "git" ? Object.keys(st.found.hosts ?? {}).filter((h) => !HOSTS[h]).map(hostName) : [];
        st.checks[scope] = { ok: null, text: elsewhere.length ? `off · ${elsewhere.join(" and ")} isn't supported yet` : "off" };
        continue;
      }
      if (DEMO) {
        st.checks[scope] = scope === "git" ? { ok: true, text: "signed in as ada" } : { ok: true, text: "signed in as Ada Lovelace", projects: ["SHOP", "OPS"] };
        continue;
      }
      runCheck(scope, async () => {
        const result = await make(settingsOf(st.form, scope), { ...process.env, ...envOf(st.form, scope) }).check();
        if (scope === "tracker") setTimeout(() => (checkLocal(), view.draw()));
        return result;
      });
    }
    view.draw();
  }

  function detect() {
    const f = st.form;
    const repos = findRepos(state.data);
    st.found.worktrees = repos.worktrees;
    st.found.hosts = repos.hosts;
    if (st.found.worktrees) f.worktrees = st.found.worktrees.root;
    // Pull requests come from a host with an adapter that some of your repos are on. With no
    // repos to go by, GitHub stays the default; with repos only elsewhere, PRs are off.
    const known = Object.keys(repos.hosts);
    const supported = known.filter((h) => HOSTS[h]).sort((a, b) => repos.hosts[b] - repos.hosts[a]);
    if (!f.touched.has("git")) f.git = supported[0] ?? (known.length ? "none" : "github");
    if (state.data) {
      st.found.keys = findKeys(state.data, st.found.worktrees);
      f.projects = st.found.keys.join(", ");
    }
    const env = DEMO ? {} : process.env;
    if (f.tracker === "none" && env.JIRA_EMAIL && env.JIRA_API_TOKEN && env.JIRA_BASE_URL) {
      f.tracker = "jira";
      f.values["tracker:jira:url"] = env.JIRA_BASE_URL;
    }
  }

  function open() {
    if (st.checked) return;
    st.checked = true;
    if (st.welcome) detect();
    check();
  }

  // New board data arrived: the welcome screen can now read your branches and agents.
  function onData() {
    if (!st.welcome || !st.checked) return;
    if (st.found.keys === undefined || !st.found.worktrees) {
      const git = st.form.git;
      detect();
      checkLocal();
      if (st.form.git !== git) check(["git"]);
    }
  }

  const leaveWelcome = () => {
    st.welcome = false;
    st.row = 0;
    view.draw();
  };

  function addJira() {
    const f = st.form;
    st.welcome = false;
    if (f.tracker !== "jira") setValue(f, "tracker", "jira");
    const list = rows();
    const empty = list.findIndex((r) => r.id.startsWith("tracker:jira:") && !getValue(f, r.id));
    st.row = empty >= 0 ? empty : list.findIndex((r) => r.id === "tracker");
    check(["tracker"]);
    if (empty >= 0) startEdit();
  }

  function save() {
    checkLocal();
    const bad = Object.entries(st.checks).find(([k, c]) => ["projects", "refresh"].includes(k) && c.ok === false);
    if (bad) {
      st.row = rows().findIndex((r) => r.id === bad[0]);
      return view.flash(`Fix ${rows()[st.row].label.toLowerCase()} first`);
    }
    if (DEMO) return view.flash("Demo mode: settings aren't saved", S.blue);
    const file = readJSON(CONFIG_FILE);
    const f = st.form;
    const set = {};
    const unset = [];
    const env = {};
    const clean = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== ""));

    set.git = f.git === "none" ? { type: "none" } : clean({ ...(file.git?.type === f.git ? file.git : {}), ...settingsOf(f, "git") });
    if (f.tracker === "none") unset.push("tracker", "jira");
    else {
      const before = file.tracker?.type === f.tracker ? file.tracker : f.tracker === "jira" && file.jira ? file.jira : {};
      set.tracker = clean({ ...before, ...settingsOf(f, "tracker") });
      unset.push("jira");
    }
    for (const scope of ["git", "tracker"]) {
      for (const field of adapters[scope][f[scope]]?.fields ?? []) {
        const id = `${scope}:${f[scope]}:${field.key}`;
        if (field.env && f.touched.has(id)) env[field.key] = f.values[id].trim();
      }
    }
    const projects = listOf(f.projects);
    if (projects.length) set.projects = projects;
    else unset.push("projects");
    if (f.worktrees.trim()) set.worktrees = f.worktrees.trim();
    else unset.push("worktrees");
    set.view = f.view;
    set.refresh = Number(f.refresh);
    try {
      saveSettings({ set, unset, env });
    } catch (e) {
      return view.flash(`! Couldn't save: ${e.message}`, S.red);
    }
    view.flash("Saved. Restarting…", S.green);
    setTimeout(view.restart, 300);
  }

  const startEdit = () => {
    st.editing = true;
    st.draft = getValue(st.form, current().id);
    view.draw();
  };

  const commit = () => {
    const r = current();
    setValue(st.form, r.id, st.draft.trim());
    st.editing = false;
    st.row = Math.min(st.row + 1, rows().length - 1);
    if (r.id.startsWith("git")) check(["git"]);
    else if (r.id.startsWith("tracker")) check(["tracker"]);
    else check([]);
  };

  const cycle = (dir) => {
    const r = current();
    if (r.kind !== "choice") return;
    const i = r.options.findIndex(([k]) => k === getValue(st.form, r.id));
    setValue(st.form, r.id, r.options[(i + dir + r.options.length) % r.options.length][0]);
    if (r.id === "git" || r.id === "tracker") check([r.id]);
    else view.draw();
  };

  const move = (d) => {
    st.row = Math.max(0, Math.min(rows().length - 1, st.row + d));
    view.draw();
  };

  const activate = () => {
    const r = current();
    if (r.kind === "button") return save();
    if (r.kind === "choice") return cycle(1);
    return startEdit();
  };

  // Returns true when the key was used, so the board doesn't act on it too.
  function key(k) {
    if (st.welcome) {
      if (k === "\r" || k === "\n") return save(), true;
      if (k === "j") return addJira(), true;
      if (k === "e") return leaveWelcome(), true;
      if (k === "r") return detect(), check(), true;
      return false;
    }
    if (st.editing) {
      if (k === "\r" || k === "\n" || k === "\t") commit();
      else if (k === "\x1b") {
        st.editing = false;
        view.draw();
      } else if (k === "\x7f" || k === "\b") st.draft = [...st.draft].slice(0, -1).join("");
      else if (k === "\x15") st.draft = "";
      else if (k === "\x17") st.draft = st.draft.replace(/\S*\s*$/, "");
      else if (!k.startsWith("\x1b") && k >= " ") st.draft += k;
      view.draw();
      return true;
    }
    if (k === "\x1b[A" || k === "k" || k === "\x1b[Z") return move(-1), true;
    if (k === "\x1b[B" || k === "j" || k === "\t") return move(1), true;
    if (k === "\x1b[D" || k === "h") return cycle(-1), true;
    if (k === "\x1b[C" || k === "l") return cycle(1), true;
    if (k === "\r" || k === "\n") return activate(), true;
    if (k === "s") return save(), true;
    if (k === "r") return check(), true;
    return false;
  }

  function click(id, again) {
    if (id === "@save") return save();
    if (id === "@jira") return addJira();
    if (id === "@edit") return leaveWelcome();
    if (st.welcome) return;
    const i = rows().findIndex((r) => r.id === id);
    if (i < 0) return;
    if (st.editing && i !== st.row) commit();
    st.row = i;
    view.draw();
    if (again) activate();
  }

  const statusSeg = (c) =>
    !c || !c.text ? []
    : c.ok === "pending" ? [["◐ ", S.blue], [c.text, S.blue]]
    : c.ok === true ? [["✓ ", S.green], [c.text, S.green]]
    : c.ok === false ? [["✗ ", S.yellow], [c.text, S.yellow]]
    : [[c.text, S.muted]];

  // One row per git host your repos are on, or the chosen host when there are no repos to go by.
  function hostRows() {
    const f = st.form;
    const hosts = st.found.hosts;
    const plural = (n) => `${n} repo${n === 1 ? "" : "s"}`;
    if (hosts === undefined) return [["Git host", [["◐", S.blue], "looking…", S.blue]]];
    const list = Object.entries(hosts).sort((a, b) => b[1] - a[1]);
    if (!list.length) {
      if (f.git === "none") return [["Git host", [["○", S.muted], "none found · e to choose one", S.muted]]];
      const c = st.checks.git;
      return [[hostName(f.git), c?.ok === "pending" ? [["◐", S.blue], "checking…", S.blue] : c?.ok ? [["✓", S.green], c.text, S.text] : [["✗", S.yellow], c?.text ?? "", S.yellow]]];
    }
    return list.slice(0, 3).map(([h, n]) => {
      if (!HOSTS[h]) return [hostName(h), [["○", S.muted], `${plural(n)} · PR status not supported yet`, S.muted]];
      if (h !== f.git) return [hostName(h), [["○", S.muted], `${plural(n)} · off`, S.muted]];
      const c = st.checks.git;
      return [hostName(h),
        !c || c.ok === "pending" ? [["◐", S.blue], "checking…", S.blue]
        : c.ok ? [["✓", S.green], `${c.text} · ${plural(n)}`, S.text]
        : [["✗", S.yellow], `${c.text} · ${plural(n)}`, S.yellow]];
    });
  }

  function renderWelcome(W, top, H) {
    const lines = [];
    const blank = " ".repeat(W);
    const f = st.form;
    const tracker = TRACKERS[f.tracker];
    const pending = (text) => [["◐", S.blue], text, S.blue];
    const fromCheck = (c, okText) =>
      !c || c.ok === "pending" ? pending("checking…")
      : c.ok === true ? [["✓", S.green], okText ?? c.text, S.text]
      : c.ok === false ? [["✗", S.yellow], c.text, S.yellow]
      : [["○", S.muted], c.text, S.muted];
    const wt = st.found.worktrees;
    const keys = st.found.keys;
    const items = [
      ...hostRows(),
      ["Worktrees", wt === undefined ? pending("looking…")
        : wt ? [["✓", S.green], `${wt.root} · ${wt.repos} repo${wt.repos === 1 ? "" : "s"}`, S.text]
        : [["○", S.muted], "none found · e to pick a folder", S.muted]],
      ["Ticket keys", keys === undefined ? pending("looking at your branches and PRs…")
        : keys.length ? [["✓", S.green], `${keys.join(", ")} · from your branches, PRs and worktrees`, S.text]
        : [["○", S.muted], "any KEY-123 · none seen yet", S.muted]],
      ["Issue tracker", tracker ? fromCheck(st.checks.tracker, `${tracker.label} · ${st.checks.tracker?.text}`)
        : [["○", S.muted], `none · j to add ${Object.values(TRACKERS).map((t) => t.label).join(" or ")}`, S.muted]],
    ];
    lines.push(blank, fit([["   ", null], ["Welcome to Nest. ", S.bold], ["Here's what I found:", S.text]], W), blank);
    for (const [label, [icon, text, style]] of items) lines.push(fit([["   ", null], icon, ["  ", null], [label, S.bold]], 22) + fit([[text, style]], W - 22));
    lines.push(blank);
    const buttons = [["@save", "⏎", " Looks good ", S.bGreen], ["@jira", "j", tracker ? " Change Jira " : " Add Jira ", S.text], ["@edit", "e", " Edit ", S.text]];
    let x = 5;
    const segs = [["     ", null]];
    const y = top + lines.length;
    for (const [id, k, label, style] of buttons) {
      const w = len(k) + len(label);
      view.state.hits.push({ key: `setup:${id}`, x0: x, x1: x + w - 1, y0: y, y1: y });
      segs.push([k, S.bCyan], [label, style], ["    ", null]);
      x += w + 4;
    }
    lines.push(fit(segs, W));
    while (lines.length < H) lines.push(blank);
    return lines.slice(0, H);
  }

  function render(W, top, H) {
    if (st.welcome) return renderWelcome(W, top, H);
    const lines = [];
    const blank = " ".repeat(W);
    const labelW = 20;
    const valueW = Math.max(24, Math.min(46, Math.floor((W - 6 - labelW) / 2)));
    const statusW = Math.max(0, W - 4 - labelW - valueW - 2);
    const list = rows();
    st.row = Math.min(st.row, list.length - 1);
    const all = [{ text: blank }];
    list.forEach((r, i) => {
      if (r.gap) all.push({ text: blank });
      const sel = i === st.row;
      const v = getValue(st.form, r.id);
      let value;
      if (r.kind === "choice") {
        value = r.options.flatMap(([k, label]) => [[k === v ? "● " : "○ ", k === v ? S.cyan : S.muted], [label, k === v ? (sel ? S.bold : S.text) : S.muted], ["   ", null]]);
      } else if (r.kind === "button") {
        value = [[" Save and restart ", sel ? S.bGreen : S.green], ["  s", S.muted]];
      } else if (sel && st.editing) {
        const shown = r.secret ? "•".repeat(Math.min(len(st.draft), valueW - 2)) : st.draft;
        const tail = [...shown].slice(-(valueW - 2)).join("");
        value = [[tail, S.text], ["▏", S.bCyan]];
      } else if (v) {
        value = [[r.secret ? "•".repeat(Math.min(len(v), 20)) : r.id === "worktrees" ? tilde(expand(v)) : v, S.text], [r.suffix ?? "", S.muted]];
      } else value = [[r.placeholder, S.muted]];
      const label = [[`${r.indent ? "  " : ""}${r.label}`, sel ? S.bCyan : r.indent ? S.muted : S.text]];
      const status = statusSeg(r.id.includes(":") ? null : st.checks[r.id]);
      const lead = fit([["  ", null], [sel ? "▸ " : "  ", S.bCyan]], 4) + fit(label, labelW);
      all.push({ id: r.id, sel, text: lead + (status.length ? fit(value, valueW) + "  " + fit(status, statusW) : fit(value, valueW + 2 + statusW)) });
    });
    const selAt = all.findIndex((l) => l.sel);
    st.scroll = Math.max(0, Math.min(st.scroll ?? 0, selAt - 1, all.length - H));
    if (selAt >= st.scroll + H) st.scroll = selAt - H + 1;
    all.slice(st.scroll, st.scroll + H).forEach((l, i) => {
      if (l.id) view.state.hits.push({ key: `setup:${l.id}`, x0: 0, x1: W - 1, y0: top + i, y1: top + i });
      lines.push(l.text);
    });
    while (lines.length < H) lines.push(blank);
    return lines;
  }

  function chips() {
    if (st.welcome) return [["Welcome  ", S.bold], ["Check what Nest found, then press ⏎ to start.", S.muted]];
    return st.form.touched.size
      ? [["Setup  ", S.bold], ["Unsaved changes. Press s to save, or switch views to leave them.", S.yellow]]
      : [["Setup  ", S.bold], ["Choose your git host and issue tracker, then press s to save.", S.muted]];
  }

  function panel(W) {
    if (st.welcome) {
      const body = [
        ...wrap("Nest looked at the GitHub CLI, your Rex agents and your folders. Nothing is saved until you press ⏎.", W - 6).map((l) => [[l, S.text]]),
        ...wrap(`Change any of it later in the Setup tab (4), or in ${tilde(CONFIG_FILE)}.`, W - 6).map((l) => [[l, S.muted]]),
        ...wrap(`Supported so far: ${Object.values(HOSTS).map((h) => h.label).join(", ")} for pull requests, ${Object.values(TRACKERS).map((t) => t.label).join(", ")} for tickets. Agents and worktrees work with any host.`, W - 6).map((l) => [[l, S.muted]]),
      ];
      return { title: [["Welcome", S.bold]], body, keys: [["⏎", "looks good"], ["j", "add Jira"], ["e", "edit"], ["r", "look again"]] };
    }
    const r = current();
    const f = st.form;
    const help = [];
    const where = (text) => help.push(["", text]);
    if (r.id === "git") {
      help.push([HOSTS[f.git]?.about ?? "Without a git host the board shows agents, worktrees and tickets, but no pull requests."]);
      where("Only GitHub so far. Saved in config.json as git.");
    } else if (r.id === "tracker") {
      help.push([TRACKERS[f.tracker]?.about ?? "Without a tracker, tickets come from the keys in branch names, PR titles and agent names."]);
      where(`Only ${Object.values(TRACKERS).map((t) => t.label).join(" and ")} so far. Saved in config.json as tracker.`);
    } else if (r.field) {
      help.push([r.field.help ?? ""]);
      where(r.field.env ? `Saved in ${tilde(ENV_FILE)}, which only you can read. A variable already set in your environment wins.` : "Saved in config.json.");
    } else if (r.id === "projects") {
      help.push(["The prefixes of your ticket keys, separated by commas, such as SHOP, OPS. rex-nest looks for them in branch names, PR titles and agent names."]);
      where("Leave it empty to match any upper-case key like ABC-123.");
    } else if (r.id === "worktrees") {
      help.push(["A folder laid out as <repo>/<branch>. Each worktree is linked to its ticket by the branch name, and the board can open it in a new tab."]);
      where("Leave it empty to skip worktrees.");
    } else if (r.id === "view") help.push(["The view the board opens on. You can switch any time with 1, 2 and 3."]);
    else if (r.id === "refresh") help.push(["How often the board fetches pull requests, tickets and agents. All open boards share one refresh."]);
    else {
      help.push([`Writes ${tilde(CONFIG_FILE)}, plus the env file for secrets you changed, and restarts the board with the new settings.`]);
      where("Other keys in config.json, such as tracker.statuses, are kept.");
    }
    const status = st.checks[r.id];
    if (status?.text && status.ok !== "pending") help.push(["", `${status.ok === true ? "✓" : status.ok === false ? "✗" : "·"} ${status.text}`]);
    const body = [];
    for (const [text, muted] of help) for (const line of wrap(muted ?? text, W - 6)) body.push([[line, muted !== undefined ? S.muted : S.text]]);
    const keys = st.editing
      ? [["⏎", "done"], ["esc", "cancel"], ["ctrl+u", "clear"]]
      : [["↑↓", "move"], ...(r.kind === "choice" ? [["←→", "change"]] : r.kind === "button" ? [["⏎", "save"]] : [["⏎", "edit"]]), ["s", "save"], ["r", "check again"]];
    return { title: [[r.kind === "button" ? "Save" : r.label, S.bold]], body, keys };
  }

  return { open, onData, key, click, render, chips, panel, editing: () => st.editing, move };
}
