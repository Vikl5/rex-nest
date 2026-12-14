local M = {}

local SHELL_FLAVOR = "com.superlogical.terminal.shell"
local LABEL = "rex-nest"
local FRESH_SECONDS = 120
local HOME = os.getenv("HOME")
local HERE = debug.getinfo(1, "S").source:gsub("^@", ""):match("(.*/)") or "./"
local BIN = HERE .. "bin/rex-nest"
local CACHE = (os.getenv("XDG_CACHE_HOME") or (HOME .. "/.cache")) .. "/rex-nest/latest.json"

local options = {
  keys = { toggle = "cmd+j", pick = "cmd+o" },
  bounds = { 0.02, 0.03, 0.96, 0.94 },
  env_file = nil,
  config = nil,
}

local function expand(path)
  if type(path) ~= "string" then return path end
  return (path:gsub("^~", HOME))
end

-- The PATH the binary runs with. The Rex server's PATH may lack the folders
-- where gh, git and rex live, so the usual ones are added, plus rex's own.
local function search_path()
  local dirs = { HOME .. "/.local/bin", "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin" }
  local rx = rex.exec({ "sh", "-c", 'dirname "$(command -v rex)"' }, { timeout = 5 })
  local rexdir = rx and rx.ok and (rx.stdout:gsub("%s+$", "")) or ""
  if rexdir ~= "" and rexdir ~= "." then dirs[#dirs + 1] = rexdir end
  return table.concat(dirs, ":")
end

local PREAMBLE = 'export PATH="$1"; [ -n "$2" ] && [ -f "$2" ] && . "$2"; [ -n "$3" ] && export REX_NEST_CONFIG="$3"; shift 3; '
  .. '[ -x "$1" ] || { echo "rex-nest: $1 is missing. Run install.sh again to get it." >&2; exit 127; }; '

-- The board exits with RESTART after its settings change, and the loop starts it again,
-- so it picks up the new config without leaving the old process behind.
local RESTART = 75

local function build(script, ...)
  local argv = {
    os.getenv("SHELL") or "/bin/sh", "-c", PREAMBLE .. script,
    "rex-nest", search_path(), expand(options.env_file) or "", options.config and rex.json.encode(options.config) or "", BIN,
  }
  for _, a in ipairs({ ... }) do argv[#argv + 1] = a end
  return argv
end

local function command(...)
  return build('exec "$@"', ...)
end

local function board_command()
  return build('export REX_NEST_RESTART=' .. RESTART .. '; while "$@"; [ $? -eq ' .. RESTART .. ' ]; do :; done', "--board")
end

local function run(argv, timeout)
  return rex.exec(argv, { timeout = timeout or 10, env = { PATH = search_path() } })
end

local TONE = {
  you = { icon = "person", word = "Needs you" },
  broken = { icon = "gear", word = "Broken" },
  ready = { icon = "star", word = "Ready" },
  busy = { icon = "clock", word = "Working" },
  waiting = { icon = "clock", word = "Waiting" },
  idle = { icon = "document", word = "Idle" },
  done = { icon = "tag", word = "Done" },
}

-- Finds the board in the session's active window. Each window has its own board.
local function find_layer(session_id)
  local view = rex.session.view { session_id = session_id }
  for _, w in ipairs((view and view.windows) or {}) do
    for _, layer in ipairs(w.window_id == view.active_window_id and w.layers or {}) do
      if layer.kind ~= "tiled" then
        for _, b in ipairs(layer.blocks or {}) do
          if b.label == LABEL then return layer end
        end
      end
    end
  end
end

local function load_data()
  local f = io.open(CACHE, "r")
  if f then
    local raw = f:read("*a")
    f:close()
    local ok, data = pcall(rex.json.decode, raw)
    if ok and data and data.generatedAt and os.time() - data.generatedAt < FRESH_SECONDS then return data end
  end
  local r = rex.exec(command("--json"), { timeout = 45 })
  if not r or not r.ok then return nil, (r and r.stderr) or "rex-nest did not run" end
  return rex.json.decode(r.stdout)
end

local function open_url(url)
  -- rex open uses the Rex client's machine, which may not be the server running this.
  run({ "rex", "open", "--", url })
end

local function app_clients()
  local ids = {}
  local list = rex.call("client.list") or {}
  for _, cl in ipairs(list.clients or {}) do
    if cl.info and cl.info.kind == "app" then ids[#ids + 1] = cl.client_id end
  end
  return ids
end

local function go_to_agent(agent)
  rex.session.focus_window { session_id = agent.sessionId, window_id = agent.windowId }
  rex.session.focus_block { session_id = agent.sessionId, block_id = agent.blockId }
  for _, client_id in ipairs(app_clients()) do
    rex.call("client.perform", {
      client_id = client_id,
      action = "session.select",
      args = { session_id = agent.sessionId, window_id = agent.windowId },
    })
  end
end

local function session_of(ctx, args)
  return (args and args.session_id) or ctx.session_id
end

local function hide_board(session_id)
  local layer = session_id and find_layer(session_id)
  if layer and layer.state ~= "minimized" then
    pcall(rex.session.set_layer_state, { session_id = session_id, layer_id = layer.layer_id, state = "minimized" })
  end
end

local function open_worktree(ctx, wt)
  rex.session.new_window {
    session_id = ctx.session_id,
    window_label = wt.repo,
    focus = true,
    layout = rex.layout.block { flavor = SHELL_FLAVOR, options = { cwd = wt.path } },
  }
end

local function pr_detail(pr)
  if pr.state == "MERGED" then return "merged" end
  if pr.draft then return "draft" end
  if pr.ci == "FAILURE" or pr.ci == "ERROR" then return "✗ checks" end
  if pr.review == "APPROVED" and pr.ci == "SUCCESS" then return "✓ ready" end
  if pr.ci == "PENDING" then return "◌ checks" end
  return "open"
end

local function ticket_menu(ctx, t)
  local items, actions = {}, {}
  local function add(item, fn)
    items[#items + 1] = item
    actions[item.id] = fn
  end
  for _, a in ipairs(t.agents or {}) do
    add({ id = "agent:" .. a.blockId, title = "Go to agent", subtitle = a.name, icon = "terminal",
          detail = a.state }, function() go_to_agent(a) end)
  end
  for _, pr in ipairs(t.prs or {}) do
    add({ id = "pr:" .. pr.url, title = "Open " .. pr.repo .. " #" .. pr.number, subtitle = "GitHub", icon = "branch",
          detail = pr_detail(pr) }, function() open_url(pr.url) end)
  end
  for _, wt in ipairs(t.worktrees or {}) do
    add({ id = "wt:" .. wt.path, title = "Open worktree in a new tab", subtitle = wt.repo .. " · " .. wt.branch,
          icon = "folder" }, function() open_worktree(ctx, wt) end)
  end
  if t.issue and t.issue.url then
    add({ id = "issue", title = "Open " .. t.key .. " in " .. (t.issue.tracker or "the tracker"), subtitle = t.title, icon = "globe",
          detail = t.issue.status or "" }, function() open_url(t.issue.url) end)
  end

  local choice = rex.ui.pick {
    title = t.key .. " · " .. t.next,
    placeholder = "What do you want to do?",
    items = items,
  }
  if choice and actions[choice] then
    hide_board(ctx.session_id)
    actions[choice]()
  end
end

function M.toggle(ctx, args)
  ctx = { session_id = session_of(ctx or {}, args) }
  local layer = find_layer(ctx.session_id)
  if layer and layer.state == "minimized" then
    pcall(rex.call, "session.resize_layer", { session_id = ctx.session_id, layer_id = layer.layer_id, bounds = options.bounds })
    rex.session.set_layer_state { session_id = ctx.session_id, layer_id = layer.layer_id, state = "normal", focus = true }
  elseif layer then
    rex.session.set_layer_state { session_id = ctx.session_id, layer_id = layer.layer_id, state = "minimized" }
  else
    rex.session.new_layer {
      session_id = ctx.session_id,
      bounds = options.bounds,
      focus = true,
      layout = {
        block = { flavor = SHELL_FLAVOR, label = LABEL, options = { shell = "none", command = board_command() } },
      },
    }
  end
end

function M.pick(ctx)
  local data, err = load_data()
  if not data then
    rex.ui.pick { title = "Nest failed", items = { { id = "x", title = tostring(err), icon = "gear" } } }
    return
  end
  local items, by_id = {}, {}
  for _, t in ipairs(data.tickets or {}) do
    local tone = TONE[t.tone] or TONE.idle
    local id = "t:" .. t.key
    by_id[id] = function() ticket_menu(ctx, t) end
    items[#items + 1] = { id = id, title = t.key .. "  " .. (t.title or ""), subtitle = "→ " .. t.next, icon = tone.icon,
                          detail = tone.word }
  end
  for _, r in ipairs(data.reviewRequests or {}) do
    local id = "r:" .. r.url
    by_id[id] = function() open_url(r.url) end
    items[#items + 1] = { id = id, title = "Review " .. r.repo .. " #" .. r.number, subtitle = r.title, icon = "link",
                          detail = "Review" }
  end
  for _, a in ipairs(data.otherAgents or {}) do
    local id = "a:" .. a.blockId
    by_id[id] = function() go_to_agent(a) end
    items[#items + 1] = { id = id, title = a.name, subtitle = "Agent without a ticket · " .. (a.place or "Rex"),
                          icon = "terminal", detail = a.state }
  end
  local choice = rex.ui.pick { title = "Nest", placeholder = "Filter tickets, reviews and agents", items = items }
  if choice and by_id[choice] then by_id[choice]() end
end

rex.action {
  name = "rex_nest_toggle",
  title = "Nest: Toggle Dashboard",
  category = "Nest",
  keywords = "agents tickets pr status overview dashboard",
  args = { session_id = "string?" },
  run = function(ctx, args) M.toggle(ctx, args) end,
}

rex.action {
  name = "rex_nest_pick",
  title = "Nest: Go to Ticket…",
  category = "Nest",
  keywords = "agents tickets pr status jump",
  run = function(ctx) M.pick(ctx) end,
}

rex.action {
  name = "rex_nest_ticket",
  title = "Nest: Ticket Actions…",
  category = "Nest",
  args = { key = "string", session_id = "string?" },
  run = function(ctx, args)
    local data, err = load_data()
    if not data then return err end
    for _, t in ipairs(data.tickets or {}) do
      if t.key == args.key then return ticket_menu({ session_id = session_of(ctx, args) }, t) end
    end
  end,
}

rex.action {
  name = "rex_nest_agent",
  title = "Nest: Go to Agent",
  category = "Nest",
  args = { target_session = "string", window_id = "string", block_id = "string", session_id = "string?" },
  run = function(ctx, args)
    hide_board(session_of(ctx, args))
    go_to_agent({ sessionId = args.target_session, windowId = args.window_id, blockId = args.block_id })
  end,
}

rex.action {
  name = "rex_nest_worktree",
  title = "Nest: Open Worktree",
  category = "Nest",
  args = { path = "string", repo = "string", session_id = "string?" },
  run = function(ctx, args)
    hide_board(session_of(ctx, args))
    open_worktree({ session_id = session_of(ctx, args) }, { path = args.path, repo = args.repo })
  end,
}

function M.setup(user)
  for k, v in pairs(user or {}) do
    if k == "keys" and type(v) == "table" then
      for name, key in pairs(v) do options.keys[name] = key end
    else
      options[k] = v
    end
  end
  if options.keys.toggle then rex.bind(options.keys.toggle, "rex_nest_toggle") end
  if options.keys.pick then rex.bind(options.keys.pick, "rex_nest_pick") end
  return M
end

return M
