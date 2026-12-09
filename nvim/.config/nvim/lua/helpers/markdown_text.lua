local ICON = "  "

local M = {}

function M.display_text(line)
  line = line:gsub("%[%[([^%]|]*)|([^%]]*)%]%]", function(_, alias)
    return ICON .. alias
  end)
  line = line:gsub("%[%[([^%]]*)%]%]", function(target)
    return ICON .. (target:match("([^/]+)$") or target)
  end)
  line = line:gsub("!?%[([^%]]*)%]%b()", function(title)
    return ICON .. title
  end)
  line = line:gsub("%[([^%]]*)%]%[[^%]]*%]", function(title)
    return ICON .. title
  end)
  return line
end

function M.width(line)
  return vim.fn.strdisplaywidth(M.display_text(line))
end

return M
