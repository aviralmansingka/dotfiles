local prettier_fts = {
  "css",
  "graphql",
  "handlebars",
  "html",
  "javascript",
  "javascriptreact",
  "json",
  "jsonc",
  "less",
  "markdown",
  "markdown.mdx",
  "scss",
  "typescript",
  "typescriptreact",
  "vue",
  "yaml",
}

local by_ft = {
  lua = { "stylua" },
  java = { "google-java-format" },
  go = { "goimports", "gofumpt" },
  bzl = { "buildifier" },
  python = { "ruff_fix", "ruff_format" },
}
for _, ft in ipairs(prettier_fts) do
  by_ft[ft] = { "prettier" }
end

local function ruff_command(_, ctx)
  local found = vim.fs.find(".venv/bin/ruff", {
    upward = true,
    type = "file",
    limit = 1,
    path = ctx.dirname,
  })[1]
  return found or "ruff"
end

return {
  "stevearc/conform.nvim",
  opts = {
    default_format_opts = { timeout_ms = 2000, lsp_format = "never" },
    formatters_by_ft = by_ft,
    formatters = {
      ["markdownlint-cli2"] = {
        prepend_args = { "--config", vim.fn.expand("~/.markdownlint-cli2.yaml") },
        condition = function()
          return true
        end,
      },
      prettier = {
        prepend_args = { "--prose-wrap", "preserve" },
      },
      ruff_fix = { command = ruff_command },
      ruff_format = { command = ruff_command },
    },
  },
}
