local M = {}

local function source_files(root)
  local files = vim.fn.glob(root .. "/3_logs/*/backlog.md", false, true)
  table.sort(files, function(a, b)
    return a > b
  end)
  return files
end

local weekdays = {
  Monday = true,
  Tuesday = true,
  Wednesday = true,
  Thursday = true,
  Friday = true,
  Saturday = true,
  Sunday = true,
}

local function date_from_heading(line)
  local weekday, date = line:match("^### ([A-Za-z]+), (%d%d%d%d%-%d%d%-%d%d)$")
  if weekdays[weekday] then
    return date, string.format("%s, %s", weekday, date)
  end
end

function M.collect(root)
  root = vim.fs.normalize(root or vim.fn.expand("~/vault"))
  local items = {}

  for _, file in ipairs(source_files(root)) do
    local date
    local day

    for line_number, line in ipairs(vim.fn.readfile(file)) do
      if line:match("^### ") then
        date, day = date_from_heading(line)
      elseif line:match("^# ") or line:match("^## ") then
        date = nil
        day = nil
      end

      local task = date and line:match("^%s*[-*]%s+%[ %]%s+(.+)$")
      if task then
        table.insert(items, {
          text = string.format("%s │ %s", date, task),
          file = file,
          pos = { line_number, 0 },
          date = date,
          day = day,
          task = task,
        })
      end
    end
  end

  return items
end

---@param agent { name: string, terminal_id?: string }
function M.activate_backlog_agent(agent)
  require("lazy").load({ plugins = { "sidekick.nvim" } })
  require("plugins.sidekick.last_session").record(agent.name, agent.terminal_id)
  require("plugins.sidekick.internal").toggle_tool_session(agent.name, true, agent.terminal_id)
end

return M
