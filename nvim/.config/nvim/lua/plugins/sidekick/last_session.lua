local M = {}

---@type string|nil
M.label = nil
---@type string|nil
M.terminal_id = nil

---@param label string|nil
---@param terminal_id? string
function M.record(label, terminal_id)
  if type(label) == "string" and label ~= "" then
    M.label = label
    M.terminal_id = terminal_id
  end
end

function M.open()
  if not M.label or M.label == "" then
    require("plugins.sidekick.cwd_picker").open()
    return
  end
  require("plugins.sidekick.internal").toggle_tool_session(M.label, true, M.terminal_id)
end

return M
