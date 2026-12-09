local INDENT = {
  c = { expandtab = true, shiftwidth = 2, tabstop = 2 },
  cpp = { expandtab = true, shiftwidth = 2, tabstop = 2 },
  objc = { expandtab = true, shiftwidth = 2, tabstop = 2 },
  objcpp = { expandtab = true, shiftwidth = 2, tabstop = 2 },
  python = { expandtab = true, shiftwidth = 4, tabstop = 4 },
  go = { expandtab = false, shiftwidth = 4, tabstop = 4 },
  rust = { expandtab = true, shiftwidth = 4, tabstop = 4 },
  lua = { expandtab = true, shiftwidth = 2, tabstop = 2 },
}

local group = vim.api.nvim_create_augroup("IndentStance", { clear = true })

vim.api.nvim_create_autocmd("FileType", {
  group = group,
  pattern = vim.tbl_keys(INDENT),
  callback = function(args)
    local stance = INDENT[args.match]
    local bo = vim.bo[args.buf]
    bo.expandtab = stance.expandtab
    bo.shiftwidth = stance.shiftwidth
    bo.tabstop = stance.tabstop
  end,
  desc = "Declare community-canonical indent for configured filetypes.",
})
