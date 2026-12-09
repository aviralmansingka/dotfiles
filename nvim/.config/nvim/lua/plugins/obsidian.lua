return {
  "epwalsh/obsidian.nvim",
  version = "*",
  lazy = true,
  ft = "markdown",
  event = {
    "BufReadPre " .. vim.fn.expand("~") .. "/vault/**.md",
    "BufNewFile " .. vim.fn.expand("~") .. "/vault/**.md",
  },
  dependencies = {
    "nvim-lua/plenary.nvim",
  },
  opts = {
    workspaces = {
      {
        name = "personal",
        path = "~/vault",
      },
    },

    daily_notes = {
      folder = "journal",
      date_format = "%Y-%m-%d",
      alias_format = "%B %-d, %Y",
      default_tags = { "daily-notes" },
      template = "daily.md",
    },

    templates = {
      folder = "templates",
      date_format = "%Y-%m-%d",
      time_format = "%H:%M",
      substitutions = {},
    },

    completion = {
      nvim_cmp = true,
      min_chars = 2,
    },

    preferred_link_style = "wiki",

    note_id_func = function(title)
      if title ~= nil then
        return title:gsub(" ", "-"):gsub("[^A-Za-z0-9-]", ""):lower()
      else
        return tostring(os.time())
      end
    end,

    note_path_func = function(spec)
      local path = spec.dir / tostring(spec.id)
      return path:with_suffix(".md")
    end,

    mappings = {
      ["gf"] = {
        action = function()
          return require("obsidian").util.gf_passthrough()
        end,
        opts = { noremap = false, expr = true, buffer = true },
      },
      ["<cr>"] = {
        action = function()
          return require("obsidian").util.smart_action()
        end,
        opts = { buffer = true, expr = true },
      },
    },

    picker = nil,

    ui = {
      enable = false,
      checkboxes = {
        [" "] = { char = "󰄱", hl_group = "ObsidianTodo" },
        ["-"] = { char = "󰥔", hl_group = "ObsidianRightArrow" },
        ["x"] = { char = "󰱒", hl_group = "ObsidianDone" },
      },
    },
  },

  keys = {
    { "<leader>of", "<cmd>ObsidianQuickSwitch<cr>", desc = "Find note" },
    { "<leader>og", "<cmd>ObsidianSearch<cr>", desc = "Grep notes" },
    {
      "<leader>oi",
      function()
        require("helpers.link_picker").open()
      end,
      desc = "Insert link",
    },
    { "<leader>on", "<cmd>ObsidianNew<cr>", desc = "New note" },

    { "<leader>oT", "<cmd>ObsidianTemplate<cr>", desc = "Insert template" },

    {
      "<leader>vb",
      function()
        require("helpers.obsidian").today()
      end,
      desc = "Open current weekly backlog",
    },
    {
      "<leader>od",
      function()
        require("helpers.obsidian").today()
      end,
      desc = "Today's backlog",
    },
    {
      "<leader>oy",
      function()
        require("helpers.obsidian").yesterday()
      end,
      desc = "Yesterday's backlog",
    },
    {
      "<leader>om",
      function()
        require("helpers.obsidian").tomorrow()
      end,
      desc = "Tomorrow's backlog",
    },

    { "<leader>or", "<cmd>ObsidianRename<cr>", desc = "Rename note" },

    { "<leader>oo", "<cmd>ObsidianOpen<cr>", desc = "Open in Obsidian" },
  },

  config = function(_, opts)
    local obsidian = require("obsidian")

    opts.daily_notes = vim.tbl_extend("force", opts.daily_notes or {}, {})

    obsidian.setup(opts)

    local backlog = require("helpers.obsidian")
    vim.api.nvim_create_user_command("VaultBacklogToday", backlog.today, { desc = "Open today's weekly backlog" })
    vim.api.nvim_create_user_command("VaultBacklogYesterday", backlog.yesterday, { desc = "Open yesterday's weekly backlog" })
    vim.api.nvim_create_user_command("VaultBacklogTomorrow", backlog.tomorrow, { desc = "Open tomorrow's weekly backlog" })
    vim.api.nvim_create_user_command("ObsidianToday", backlog.today, { desc = "Open today's weekly backlog" })
    vim.api.nvim_create_user_command("ObsidianYesterday", backlog.yesterday, { desc = "Open yesterday's weekly backlog" })
    vim.api.nvim_create_user_command("ObsidianTomorrow", backlog.tomorrow, { desc = "Open tomorrow's weekly backlog" })
  end,
}
