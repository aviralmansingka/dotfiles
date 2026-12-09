local cuda_lsp = require("helpers.cuda_lsp")

--- @return string? src, string? out
local function c_source_and_binary()
  local src = vim.api.nvim_buf_get_name(0)
  if src == "" then
    return nil, nil
  end
  local stem = vim.fn.fnamemodify(src, ":t:r")
  local out = vim.fn.stdpath("cache") .. "/c-build/" .. stem
  vim.fn.mkdir(vim.fn.fnamemodify(out, ":h"), "p")
  return src, out
end

local function c_compile_args(src, out)
  return { "cc", "-g", "-O0", "-Wall", "-Wextra", src, "-o", out }
end

local function show_build_errors(errs)
  local qf = {}
  for line in (errs or ""):gmatch("[^\r\n]+") do
    local f, l, c, m = line:match("^([^:]+):(%d+):(%d+):%s*(.*)$")
    if f and l then
      table.insert(qf, {
        filename = f,
        lnum = tonumber(l),
        col = tonumber(c),
        text = m,
      })
    end
  end
  if #qf > 0 then
    vim.fn.setqflist(qf, "r")
    vim.cmd("copen")
  end
end

--- @return string?
local function c_build_sync()
  local src, out = c_source_and_binary()
  if not src then
    vim.notify("C: save the buffer first", vim.log.levels.WARN)
    return nil
  end
  local res = vim.system(c_compile_args(src, out), { text = true }):wait()
  if res.code ~= 0 then
    vim.notify("C: build failed (exit " .. res.code .. ")", vim.log.levels.ERROR)
    show_build_errors((res.stderr or "") .. (res.stdout or ""))
    return nil
  end
  return out
end

--- @param on_success? function(string)
local function c_build_async(on_success)
  local src, out = c_source_and_binary()
  if not src then
    vim.notify("C: save the buffer first", vim.log.levels.WARN)
    return
  end
  local stem = vim.fn.fnamemodify(src, ":t:r")
  vim.notify("C: building " .. stem .. " …")
  vim.system(c_compile_args(src, out), { text = true }, function(obj)
    vim.schedule(function()
      if obj.code == 0 then
        vim.notify("C: built " .. stem, vim.log.levels.INFO)
        if on_success then
          on_success(out, stem)
        end
      else
        vim.notify("C: build failed (exit " .. obj.code .. ")", vim.log.levels.ERROR)
        show_build_errors((obj.stderr or "") .. (obj.stdout or ""))
      end
    end)
  end)
end

local BUILD_LAUNCH_CFG = {
  type = "codelldb",
  request = "launch",
  name = "C: Build & Launch current file",
  program = c_build_sync,
  cwd = "${workspaceFolder}",
  stopOnEntry = false,
}

local function c_debug()
  local ok, dap = pcall(require, "dap")
  if not ok then
    vim.notify("C: nvim-dap not loaded", vim.log.levels.ERROR)
    return
  end
  for _, cfg in ipairs(dap.configurations.c or {}) do
    if cfg.name == BUILD_LAUNCH_CFG.name then
      dap.run(cfg)
      return
    end
  end
  c_build_async(function(out)
    local inline = vim.deepcopy(BUILD_LAUNCH_CFG)
    inline.program = out
    dap.run(inline)
  end)
end

local function setup_c_buffer(bufnr)
  local function cmd(name, fn, desc)
    vim.api.nvim_buf_create_user_command(bufnr, name, fn, { desc = desc, force = true })
  end
  local function map(lhs, fn, desc)
    vim.keymap.set("n", lhs, fn, { buffer = bufnr, desc = desc, silent = true })
  end

  cmd("Cbuild", function() c_build_async() end, "C: build current file")
  cmd("Crun", function()
    c_build_async(function(out)
      vim.cmd("botright 15split | terminal " .. vim.fn.shellescape(out))
    end)
  end, "C: build + run current file in a terminal split")
  cmd("Cdebug", c_debug, "C: build + debug current file (codelldb)")

  map("<leader>Cb", function() c_build_async() end, "C: Build current file")
  map("<leader>Cr", function()
    c_build_async(function(out)
      vim.cmd("botright 15split | terminal " .. vim.fn.shellescape(out))
    end)
  end, "C: Run current file (build + terminal)")
  map("<leader>Cd", c_debug, "C: Build & Debug current file (codelldb)")
  map("<leader>Ca", "<cmd>ClangdAST<cr>", "C: clangd AST view")
  map("<leader>Ct", "<cmd>ClangdTypeHierarchy<cr>", "C: clangd type hierarchy")
end

local c_aug = vim.api.nvim_create_augroup("c_lang", { clear = true })
vim.api.nvim_create_autocmd("LspAttach", {
  group = c_aug,
  callback = function(args)
    local client = vim.lsp.get_client_by_id(args.data.client_id)
    if not client or client.name ~= "clangd" then
      return
    end
    if vim.bo[args.buf].filetype == "cuda" then
      cuda_lsp.notify_if_unsupported(args.buf)
    end
  end,
})
vim.api.nvim_create_autocmd("FileType", {
  group = c_aug,
  pattern = { "c", "cpp", "objc", "objcpp" },
  callback = function(args)
    setup_c_buffer(args.buf)
  end,
})

return {
  { import = "lazyvim.plugins.extras.lang.clangd" },

  {
    "neovim/nvim-lspconfig",
    opts = {
      servers = {
        clangd = {
          cmd = {
            "clangd",
            "--background-index",
            "--clang-tidy",
            "--header-insertion=iwyu",
            "--completion-style=detailed",
            "--function-arg-placeholders=true",
            "--fallback-style=llvm",
          },
        },
      },
    },
  },

  {
    "stevearc/conform.nvim",
    opts = {
      formatters_by_ft = {
        c = { "clang-format" },
        cpp = { "clang-format" },
        objc = { "clang-format" },
        objcpp = { "clang-format" },
      },
    },
  },

  {
    "nvim-treesitter/nvim-treesitter",
    opts = function(_, opts)
      opts.ensure_installed = opts.ensure_installed or {}
      vim.list_extend(opts.ensure_installed, { "c", "cpp" })
    end,
  },

  {
    "mfussenegger/nvim-dap",
    optional = true,
    opts = function()
      local dap = require("dap")
      if not dap.adapters.codelldb then
        dap.adapters.codelldb = {
          type = "server",
          host = "localhost",
          port = "${port}",
          executable = { command = "codelldb", args = { "--port", "${port}" } },
        }
      end
      for _, lang in ipairs({ "c", "cpp" }) do
        dap.configurations[lang] = dap.configurations[lang] or {}
        local present = false
        for _, cfg in ipairs(dap.configurations[lang]) do
          if cfg.name == BUILD_LAUNCH_CFG.name then
            present = true
            break
          end
        end
        if not present then
          table.insert(dap.configurations[lang], 1, BUILD_LAUNCH_CFG)
        end
      end
    end,
  },

}
