local M = {}

local PREFIXES = {
  nit = "nit: ",
  q = "Q: ",
  b = "blocker: ",
  ["+"] = "+1, ",
}

---@param kind string one of "nit", "q", "b", "+"
function M.compose(kind)
  local prefix = PREFIXES[kind]
  if not prefix then
    vim.notify("comment_templates: unknown kind " .. tostring(kind), vim.log.levels.ERROR)
    return
  end

  local ok, reviews = pcall(require, "octo.reviews")
  if not ok then
    vim.notify("octo.reviews not available", vim.log.levels.ERROR)
    return
  end

  local review = reviews.get_current_review()
  if not review or review.id == -1 then
    vim.notify("comment_templates: no active review (use <leader>OO to start one)", vim.log.levels.WARN)
    return
  end

  reviews.add_review_comment(false)

  vim.schedule(function()
    vim.api.nvim_feedkeys(prefix, "n", false)
  end)
end

return M
