local function find_upward(rel_path, start_dir)
  local found = vim.fs.find(rel_path, {
    upward = true,
    type = "file",
    limit = 1,
    path = start_dir or vim.fn.getcwd(),
  })
  return found[1]
end

local function find_venv_python(start_dir)
  return find_upward(".venv/bin/python", start_dir)
end

local function find_venv_ruff(start_dir)
  return find_upward(".venv/bin/ruff", start_dir)
end

local function attach_python_keymaps(bufnr)
  local function map(lhs, rhs, desc)
    vim.keymap.set("n", lhs, rhs, { buffer = bufnr, desc = desc })
  end
  map("<leader>pr", "<cmd>LspRestart<cr>", "Python: Restart LSP")
  map("<leader>tT", function()
    local buf = vim.api.nvim_buf_get_name(0)
    local from = (buf ~= "" and vim.fn.fnamemodify(buf, ":p:h")) or vim.uv.cwd()
    local root = vim.fs.root(from, "pyproject.toml") or from
    require("neotest").run.run(root)
  end, "Run All Tests in Python Project (Neotest)")
end

return {
  {
    "neovim/nvim-lspconfig",
    init = function()
      vim.api.nvim_create_autocmd("LspAttach", {
        callback = function(args)
          local client = vim.lsp.get_client_by_id(args.data.client_id)
          if not client then
            return
          end
          if client.name ~= "basedpyright" and client.name ~= "ruff" then
            return
          end
          attach_python_keymaps(args.buf)
        end,
      })
    end,
    opts = function(_, opts)
      opts.servers = opts.servers or {}

      local venv_py = find_venv_python()
      local venv_ruff = find_venv_ruff()

      opts.servers.basedpyright = vim.tbl_deep_extend("force", opts.servers.basedpyright or {}, {
        handlers = {
          ["textDocument/publishDiagnostics"] = function() end,
          ["textDocument/diagnostic"] = function() end,
        },
        on_init = function(client)
          client.server_capabilities.diagnosticProvider = nil
        end,
        on_attach = function(client, bufnr)
          vim.diagnostic.reset(vim.lsp.diagnostic.get_namespace(client.id, false), bufnr)
          vim.diagnostic.reset(vim.lsp.diagnostic.get_namespace(client.id, true), bufnr)
        end,
        settings = {
          basedpyright = {
            analysis = {
              typeCheckingMode = "standard",
              diagnosticMode = "openFilesOnly",
              useLibraryCodeForTypes = true,
              autoImportCompletions = true,
              autoSearchPaths = true,
            },
          },
          python = venv_py and { pythonPath = venv_py } or {},
        },
      })

      if venv_ruff and vim.fn.executable(venv_ruff) == 1 then
        opts.servers.ruff = vim.tbl_deep_extend("force", opts.servers.ruff or {}, {
          cmd = { venv_ruff, "server" },
        })
      end
    end,
  },

  {
    "mfussenegger/nvim-dap-python",
    optional = true,
    init = function()
      local resolved_for = {}
      vim.api.nvim_create_autocmd("BufEnter", {
        pattern = "*.py",
        callback = function(args)
          local root = vim.fs.root(args.buf, { ".venv", "pyproject.toml" })
          if not root or resolved_for[root] then
            return
          end
          local venv_py = root .. "/.venv/bin/python"
          if vim.fn.executable(venv_py) == 1 then
            local ok, dap_python = pcall(require, "dap-python")
            if ok then
              dap_python.setup(venv_py)
              resolved_for[root] = true
            end
          end
        end,
      })
    end,
  },

  {
    "nvim-neotest/neotest",
    optional = true,
    opts = {
      adapters = {
        ["neotest-python"] = {
          runner = "pytest",
          python = function()
            return find_venv_python() or "python"
          end,
          args = { "--no-header", "--no-cov" },
        },
      },
    },
    init = function()
      local function patch_python_adapter()
        local ok, ncfg = pcall(require, "neotest.config")
        if not ok or not ncfg or not ncfg.adapters then
          return
        end
        for _, adapter in ipairs(ncfg.adapters) do
          if adapter.name == "neotest-python" and not adapter._cwd_uvroot_patched then
            local original_build_spec = adapter.build_spec
            adapter.build_spec = function(args)
              local spec = original_build_spec(args)
              if spec then
                local pos = args.tree:data()
                local lock = find_upward("uv.lock", vim.fn.fnamemodify(pos.path, ":h"))
                if lock then
                  local root = vim.fn.fnamemodify(lock, ":h")
                  spec.cwd = root
                  if type(spec.strategy) == "table" then
                    spec.strategy.cwd = root
                  end
                end
              end
              return spec
            end
            adapter._cwd_uvroot_patched = true
          end
        end
      end

      vim.api.nvim_create_autocmd("User", {
        pattern = "LazyLoad",
        callback = function(args)
          if args.data == "neotest" then
            patch_python_adapter()
          end
        end,
      })

      if package.loaded["neotest"] then
        patch_python_adapter()
      end
    end,
  },
}
