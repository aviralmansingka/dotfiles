return {
  "neovim/nvim-lspconfig",
  opts = function(_, opts)
    vim.lsp.handlers["textDocument/signatureHelp"] = function(err, result, ctx, config)
      vim.lsp.handlers.signature_help(err, result, ctx, vim.tbl_deep_extend("force", config or {}, {
        border = "rounded",
      }))
    end

    opts.servers = opts.servers or {}

    opts.servers.copilot = { enabled = false }

    opts.servers.lua_ls = {
      filetypes = { "lua" },
      settings = {
        Lua = {
          runtime = {
            version = "LuaJIT",
          },
          diagnostics = {
            globals = { "vim" },
          },
          workspace = {
            library = vim.api.nvim_get_runtime_file("", true),
            checkThirdParty = false,
          },
          codeLens = {
            enable = true,
          },
          completion = {
            callSnippet = "Replace",
          },
          doc = {
            privateName = { "^_" },
          },
          hint = {
            enable = true,
            setType = false,
            paramType = true,
            paramName = false,
            semicolon = false,
            arrayIndex = false,
          },
          telemetry = {
            enable = false,
          },
        },
      },
    }

    return opts
  end,
}
