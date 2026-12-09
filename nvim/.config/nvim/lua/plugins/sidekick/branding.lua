local internal = require("plugins.sidekick.internal")

local M = {}

M.colors = {
  codex = "#89b482",
  pi = "#fabd2f",
  ask = "#83a598",
  edit = "#8f3f71",
}

M.fallback_color = "#7C7C7C"

M.branch_color = "#d3869b"
M.branch_glyph = ""
M.dir_glyph = ""

local ROUNDED = { "╭", "─", "╮", "│", "╯", "─", "╰", "│" }

local function capitalize(name)
  if not name or name == "" then
    return ""
  end
  return name:sub(1, 1):upper() .. name:sub(2)
end

---@param label string
---@return string|nil
function M.tool_of(label)
  if type(label) ~= "string" or label == "" then
    return nil
  end
  if internal.tool_commands[label] then
    return label
  end
  for tool, _ in pairs(internal.tool_commands) do
    if label == tool or label:sub(1, #tool + 1) == tool .. "-" then
      return tool
    end
  end
  return nil
end

---@param label string
---@return string hex color
function M.color_of(label)
  local tool = M.tool_of(label)
  return (tool and M.colors[tool]) or M.fallback_color
end

---@param tool string|nil
---@return { border: string, title: string }
function M.hl_groups(tool)
  local suffix = tool and capitalize(tool) or "Fallback"
  return {
    border = "SidekickBorder" .. suffix,
    title = "SidekickTitle" .. suffix,
  }
end

function M.ensure_highlights()
  local groups = {}
  for tool, _ in pairs(M.colors) do
    groups[tool] = true
  end
  groups.fallback = true
  for tool, _ in pairs(groups) do
    local color = M.colors[tool] or M.fallback_color
    local hl = M.hl_groups(tool == "fallback" and nil or tool)
    vim.api.nvim_set_hl(0, hl.border, { fg = color, default = false })
    vim.api.nvim_set_hl(0, hl.title, { fg = color, bold = true, default = false })
  end
  vim.api.nvim_set_hl(0, "SidekickBranch", { fg = M.branch_color, bold = true, default = false })
end

---@param tool string|nil
---@return table
function M.border_spec(tool)
  local hl = M.hl_groups(tool)
  local out = {}
  for i, ch in ipairs(ROUNDED) do
    out[i] = { ch, hl.border }
  end
  return out
end

---@param tool string|nil
---@param session_name string
---@param branch string|nil
---@return table
function M.title_spec(tool, session_name, branch)
  local hl = M.hl_groups(tool)
  if branch and branch ~= "" then
    return {
      { string.format(" %s ", session_name), hl.title },
      { "· ", "Comment" },
      { string.format("%s %s ", M.branch_glyph, branch), "SidekickBranch" },
    }
  end
  return { { string.format(" %s ", session_name), hl.title } }
end

---@param tool string|nil
---@param session_name string
---@param branch string|nil
---@return string
function M.winbar_spec(tool, session_name, branch)
  local hl = M.hl_groups(tool)
  local s = string.format(" %%#%s#%s ", hl.title, session_name)
  if branch and branch ~= "" then
    s = s
      .. string.format("%%#Comment#· %%#SidekickBranch#%s %s", M.branch_glyph, branch)
  end
  return s
end

---@param terminal table
---@return string|nil tool, string session_name, string|nil branch
local function infer_terminal_branding(terminal)
  local tool_name = terminal.tool and terminal.tool.name or nil
  local tool = M.tool_of(tool_name)
  local session_name = tool_name or "sidekick"
  local cwd = require("plugins.sidekick.starship").cwd_for_terminal(terminal)
  local branch = require("plugins.sidekick.branch").current(cwd)
  return tool, session_name, branch
end

---@param win integer
---@param tool string|nil
---@param session_name string
---@param branch string|nil
function M.apply_to_split(win, tool, session_name, branch)
  if not vim.api.nvim_win_is_valid(win) then
    return
  end
  local hl = M.hl_groups(tool)
  vim.wo[win].winbar = M.winbar_spec(tool, session_name, branch)
  vim.wo[win].winhighlight = "WinSeparator:" .. hl.border
end

---@param terminal table sidekick.cli.Terminal
---@param win integer
function M.apply_split_for(terminal, win)
  if not terminal then
    return
  end
  local tool, session_name, branch = infer_terminal_branding(terminal)
  M.apply_to_split(win, tool, session_name, branch)
end

---@param win integer
function M.clear_split_styling(win)
  if not vim.api.nvim_win_is_valid(win) then
    return
  end
  vim.wo[win].winbar = ""
  vim.wo[win].winhighlight = ""
end

---@param terminal table sidekick.cli.Terminal
function M.apply(terminal)
  if not terminal or not terminal.opts then
    return
  end
  local tool, session_name, branch = infer_terminal_branding(terminal)
  if terminal.opts.layout == "float" and terminal.opts.float then
    terminal.opts.float.border = M.border_spec(tool)
    terminal.opts.float.title = M.title_spec(tool, session_name, branch)
    terminal.opts.float.title_pos = "center"
    return
  end
  vim.schedule(function()
    if terminal.win and vim.api.nvim_win_is_valid(terminal.win) then
      M.apply_to_split(terminal.win, tool, session_name, branch)
    end
  end)
end

return M
