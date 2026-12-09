local M = {}

local function strip_fences(text)
  text = text:gsub('^```[%w_-]*\n', '')
  text = text:gsub('\n```%s*$', '')
  return text
end

---@param text string
---@return string[]?, string? error
function M.parse(text)
  text = (text or ''):gsub('^%s+', ''):gsub('%s+$', '')
  if text == '' then return nil, 'empty reply' end
  text = strip_fences(text)

  local raw_lines = {}
  for line in (text .. '\n'):gmatch('([^\n]*)\n') do
    raw_lines[#raw_lines + 1] = line
  end

  local diff_start
  for i, line in ipairs(raw_lines) do
    if line:match('^%-%-%-%s') or line:match('^%+%+%+%s') or line:match('^@@') then
      diff_start = i
      break
    end
  end
  if not diff_start then
    for _, line in ipairs(raw_lines) do
      if line:gsub('%s+$', '') == 'NOOP' then return {}, nil end
    end
    return nil, 'no diff or NOOP found'
  end

  local saw_hunk = false
  local added = {}
  for i = diff_start, #raw_lines do
    local line = raw_lines[i]
    if line:match('^%-%-%-%s') or line:match('^%+%+%+%s') then
    elseif line:match('^@@') then
      if saw_hunk then
        return nil, 'multiple hunks not allowed (one hunk covers the whole highlighted range)'
      end
      if not line:match('^@@%s*%-(%d+),?(%d*)%s+%+(%d+),?(%d*)%s*@@') then
        return nil, 'malformed hunk header: ' .. line
      end
      saw_hunk = true
    elseif saw_hunk then
      local prefix = line:sub(1, 1)
      if prefix == '+' then
        added[#added + 1] = line:sub(2)
      end
    end
  end

  if not saw_hunk then return nil, 'no hunk found in diff' end
  return added, nil
end

return M
