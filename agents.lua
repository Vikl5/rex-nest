local TERMINAL = "com.superlogical.terminal"
local agents = {}

local function method(session_id, block_id, name)
  return rex.call("block.method", { session_id = session_id, block_id = block_id, method = name, args = {} })
end

local list = rex.call("session.list") or {}
for _, s in ipairs(list.sessions or {}) do
  rex.session.attach { session_id = s.session_id }
  local view = rex.session.view { session_id = s.session_id }
  for _, w in ipairs((view and view.windows) or {}) do
    for _, layer in ipairs(w.layers or {}) do
      for _, b in ipairs(layer.blocks or {}) do
        if b.creator_name == TERMINAL then
          local status = method(s.session_id, b.block_id, "program_status")
          local root
          for _, r in ipairs((status and status.records) or {}) do
            local app = r.effective_app or r.app
            if r.id == nil and app and app ~= "rex-nest" then root = r end
          end
          if root then
            local title = method(s.session_id, b.block_id, "title")
            local proc = method(s.session_id, b.block_id, "process")
            agents[#agents + 1] = {
              session_id = s.session_id,
              session_label = s.label,
              window_id = w.window_id,
              block_id = b.block_id,
              app = root.effective_app or root.app,
              state = root.state,
              kind = root.kind,
              msg = root.msg,
              updated_at = root.updated_at,
              title = title and title.title,
              cwd = proc and proc.foreground and proc.foreground.cwd,
            }
          end
        end
      end
    end
  end
end

return agents
