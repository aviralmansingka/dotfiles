vim.opt_local.textwidth = 99
vim.opt_local.colorcolumn = "100"
vim.opt_local.wrap = false
vim.opt_local.number = false
vim.opt_local.relativenumber = false
vim.opt_local.formatexpr = "v:lua.require'helpers.markdown_wrap'.formatexpr()"

vim.opt_local.listchars = vim.tbl_extend("force", vim.opt_local.listchars:get(), { trail = "·" })

vim.keymap.set("i", "<tab>", "<cmd>AutolistTab<cr>", { buffer = true })
vim.keymap.set("i", "<s-tab>", "<cmd>AutolistShiftTab<cr>", { buffer = true })

require("helpers.markdown_links").setup()
require("helpers.markdown_motions").setup()

local function autoformat_enabled()
  local buffer = vim.b.autoformat
  if buffer ~= nil then
    return buffer
  end
  return vim.g.autoformat == nil or vim.g.autoformat
end

vim.api.nvim_create_autocmd("BufWritePre", {
  buffer = vim.api.nvim_get_current_buf(),
  group = vim.api.nvim_create_augroup("markdown_visible_wrap", { clear = false }),
  callback = function()
    if autoformat_enabled() then
      require("helpers.markdown_wrap").buffer()
    end
  end,
})
