return {
  {
    "folke/noice.nvim",
    keys = {
      { "<C-b>", false, mode = { "n", "i", "s" } },
    },
    opts = function(_, opts)
      opts.lsp = opts.lsp or {}
      opts.lsp.signature = vim.tbl_deep_extend("force", opts.lsp.signature or {}, { enabled = false })
      return opts
    end,
  },
}
