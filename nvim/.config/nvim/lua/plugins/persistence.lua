return {
  "folke/persistence.nvim",
  event = "VeryLazy",
  opts = {
    dir = vim.fn.stdpath("state") .. "/sessions/",
    options = { "buffers", "curdir", "tabpages", "winsize", "winpos", "folds", "globals" },
    pre_save = function()
      vim.g.NvimWorkspaceTabs = vim.json.encode(require("helpers.workspace").snapshot())
    end,
  },
  config = function(_, opts)
    require("persistence").setup(opts)

    vim.api.nvim_create_autocmd("User", {
      pattern = "PersistenceSavePre",
      callback = function()
        opts.pre_save()
      end,
    })

    vim.keymap.set("n", "<leader>qs", function()
      require("persistence").load()
    end, { desc = "Restore session" })

    vim.keymap.set("n", "<leader>ql", function()
      require("persistence").load({ last = true })
    end, { desc = "Restore last session" })

    vim.keymap.set("n", "<leader>qd", function()
      require("persistence").stop()
    end, { desc = "Don't save current session" })
  end,
}
