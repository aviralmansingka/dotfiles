local M = {}

---@return "rex"|nil
function M.kind()
  local block = vim.env.REX_BLOCK
  if not block or block == "" then
    return nil
  end
  local marked = (vim.env.REX_SESSION or "") ~= ""
    or (vim.env.REX_SERVER or "") ~= ""
    or (vim.env.TERM_PROGRAM or "") == "rex"
  return marked and "rex" or nil
end

---@return table|nil adapter
function M.backend()
  if M.kind() == "rex" then
    return require("plugins.agent.rex")
  end
  return nil
end

return M
