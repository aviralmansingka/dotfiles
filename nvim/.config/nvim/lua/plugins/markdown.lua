local VAULT_DIR = vim.fn.expand("~/vault/")
local LEGACY_TODO_PREFIXES = {
  VAULT_DIR .. "journal/",
  VAULT_DIR .. "3_log/",
  VAULT_DIR .. "5_modal/logs/",
}

local EXCLUDED_TODO_PREFIXES = {
  VAULT_DIR .. ".git/",
  VAULT_DIR .. ".obsidian/",
  VAULT_DIR .. "templates/",
}

local function starts_with(value, prefix)
  return value:sub(1, #prefix) == prefix
end

local function relative_to_vault(file)
  if starts_with(file, VAULT_DIR) then
    return file:sub(#VAULT_DIR + 1)
  end
  return vim.fn.fnamemodify(file, ":~")
end

local function is_active_todo_file(file)
  for _, prefix in ipairs(LEGACY_TODO_PREFIXES) do
    if starts_with(file, prefix) then
      return false
    end
  end

  for _, prefix in ipairs(EXCLUDED_TODO_PREFIXES) do
    if starts_with(file, prefix) then
      return false
    end
  end

  return true
end

local function get_active_markdown_files()
  local files = {}
  for _, file in ipairs(vim.fn.glob(VAULT_DIR .. "**/*.md", false, true)) do
    if is_active_todo_file(file) then
      table.insert(files, file)
    end
  end
  return files
end

return {
  {
    "mfussenegger/nvim-lint",
    opts = {
      linters = {
        ["markdownlint-cli2"] = {
          condition = function()
            return not vim.b.capture_buffer
          end,
          args = { "--config", vim.fn.expand("~/.markdownlint-cli2.yaml"), "-" },
        },
      },
    },
  },
  {
    "gaoDean/autolist.nvim",
    ft = { "markdown" },
    config = function(_, opts)
      require("autolist").setup(opts)
      vim.keymap.set("i", "<CR>", "<CR><cmd>AutolistNewBullet<cr>")
      vim.keymap.set("n", "o", "o<cmd>AutolistNewBullet<cr>")
      vim.keymap.set("n", "O", "O<cmd>AutolistNewBulletBefore<cr>")
      vim.keymap.set("n", "<CR>", "<cmd>AutolistToggleCheckbox<CR>")
      vim.keymap.set("n", "<C-r>", "<cmd>AutolistRecalculate<cr>")

      vim.keymap.set("n", "<leader>cn", require("autolist").cycle_next_dr, { expr = true })
      vim.keymap.set("n", "<leader>cp", require("autolist").cycle_prev_dr, { expr = true })

      vim.keymap.set("n", ">>", ">><cmd>AutolistRecalculate<cr>")
      vim.keymap.set("n", "<<", "<<<cmd>AutolistRecalculate<cr>")
      vim.keymap.set("n", "dd", "dd<cmd>AutolistRecalculate<cr>")
      vim.keymap.set("v", "d", "d<cmd>AutolistRecalculate<cr>")
    end,
  },
  {
    "MeanderingProgrammer/render-markdown.nvim",
    dependencies = { "nvim-treesitter/nvim-treesitter", "nvim-tree/nvim-web-devicons" },
    ft = { "markdown", "octo" },
    init = function()
      require("helpers.markdown_ansi").setup()
      require("helpers.mermaid_render").setup_inline()
      require("helpers.reader").setup()
    end,
    keys = {
      {
        "<leader>mr",
        function()
          require("helpers.reader").toggle()
        end,
        desc = "Reader column (toggle)",
      },
      {
        "<leader>ft",
        function()
          local function get_todos()
            local todos = {}

            for _, file in ipairs(get_active_markdown_files()) do
              local lines = vim.fn.readfile(file)
              local in_habit_section = false
              local current_section = ""

              for i, line in ipairs(lines) do
                if line:match("^## ") then
                  current_section = line:match("^## (.+)")
                  in_habit_section = (current_section == "Habit Tracking")
                elseif line:match("^# ") then
                  current_section = line:match("^# (.+)")
                  in_habit_section = false
                end

                if not in_habit_section and line:match("^%s*- %[ %]") then
                  local todo_text = line:match("^%s*- %[ %] (.+)")
                  if todo_text then
                    local display = string.format(
                      "%s:%d [%s] %s",
                      relative_to_vault(file),
                      i,
                      current_section or "General",
                      todo_text
                    )
                    table.insert(todos, {
                      text = display,
                      file = file,
                      pos = { i, 0 },
                    })
                  end
                end
              end
            end

            return todos
          end

          Snacks.picker.pick({
            source = "active-vault-todos",
            items = get_todos(),
            title = "Active Vault Todos (excluding legacy logs and habits)",
            preview = "file",
          })
        end,
        desc = "Find active vault todos",
      },
      {
        "<leader>fT",
        function()
          local function get_todos_with_tags()
            local todos = {}

            for _, file in ipairs(get_active_markdown_files()) do
              local lines = vim.fn.readfile(file)
              local in_habit_section = false
              local current_section = ""

              for i, line in ipairs(lines) do
                if line:match("^## ") then
                  current_section = line:match("^## (.+)")
                  in_habit_section = (current_section == "Habit Tracking")
                elseif line:match("^# ") then
                  current_section = line:match("^# (.+)")
                  in_habit_section = false
                end

                if not in_habit_section and line:match("^%s*- %[ %]") then
                  local todo_text = line:match("^%s*- %[ %] (.+)")
                  if todo_text then
                    local tags = {}
                    for tag in todo_text:gmatch("#([%w_/-]+)") do
                      table.insert(tags, tag)
                    end

                    local tags_str = #tags > 0 and (" #" .. table.concat(tags, " #")) or ""
                    local display = string.format(
                      "%s:%d [%s] %s%s",
                      relative_to_vault(file),
                      i,
                      current_section or "General",
                      todo_text,
                      tags_str
                    )
                    table.insert(todos, {
                      text = display,
                      file = file,
                      pos = { i, 0 },
                      tags = tags,
                      todo_text = todo_text,
                    })
                  end
                end
              end
            end

            return todos
          end

          Snacks.picker.pick({
            source = "active-vault-todos-tags",
            items = get_todos_with_tags(),
            title = "Active Vault Todos by Tag (type #tagname to filter)",
            preview = "file",
          })
        end,
        desc = "Find active vault todos by tag",
      },
      {
        "<leader>vf",
        require("helpers.vault_features").open,
        desc = "Find active vault features",
      },
      {
        "<leader>vt",
        function()
          local items = require("helpers.vault_work_items").collect()
          if #items == 0 then
            vim.notify("No unchecked backlog items found", vim.log.levels.INFO)
            return
          end

          Snacks.picker.pick({
            source = "unchecked-backlog-items",
            items = items,
            title = string.format("Unchecked Backlog Items (%d)", #items),
            format = "text",
            preview = "file",
            actions = {
            },
          })
        end,
        desc = "Find unchecked backlog items",
      },
      {
        "<leader>ot",
        function()
          local vault_dir = VAULT_DIR

          local function get_tags()
            local tag_files = {}
            local files = vim.fn.glob(vault_dir .. "**/*.md", false, true)

            for _, file in ipairs(files) do
              local lines = vim.fn.readfile(file)
              local in_frontmatter = false
              local in_tags_section = false
              local frontmatter_done = false

              for i, line in ipairs(lines) do
                if i == 1 and line == "---" then
                  in_frontmatter = true
                elseif in_frontmatter and line == "---" then
                  in_frontmatter = false
                  in_tags_section = false
                  frontmatter_done = true
                end

                if in_frontmatter then
                  if line:match("^tags:") then
                    in_tags_section = true
                    local array_tags = line:match("^tags:%s*%[(.+)%]")
                    if array_tags then
                      for tag in array_tags:gmatch("[^,%s%[%]]+") do
                        tag = tag:gsub('^"', ""):gsub('"$', ""):gsub("^'", ""):gsub("'$", "")
                        if tag ~= "" then
                          tag_files[tag] = tag_files[tag] or {}
                          table.insert(tag_files[tag], { file = file, line = i })
                        end
                      end
                      in_tags_section = false
                    end
                  elseif in_tags_section then
                    if line:match("^[%w_-]+:") and not line:match("^%s") then
                      in_tags_section = false
                    elseif line:match("^%s*-%s") then
                      local list_tag = line:match("^%s*-%s+(.+)%s*$")
                      if list_tag then
                        list_tag = list_tag:gsub('^"', ""):gsub('"$', ""):gsub("^'", ""):gsub("'$", "")
                        if list_tag ~= "" then
                          tag_files[list_tag] = tag_files[list_tag] or {}
                          table.insert(tag_files[list_tag], { file = file, line = i })
                        end
                      end
                    end
                  end
                end

                if frontmatter_done or (i == 1 and line ~= "---") then
                  for tag in line:gmatch("#([%w_/-]+)") do
                    if not line:match("^#") and not line:match("^%s*```") then
                      tag_files[tag] = tag_files[tag] or {}
                      table.insert(tag_files[tag], { file = file, line = i })
                    end
                  end
                end
              end
            end

            local items = {}
            for tag, locations in pairs(tag_files) do
              for _, loc in ipairs(locations) do
                local filename = vim.fn.fnamemodify(loc.file, ":t:r")
                table.insert(items, {
                  text = string.format("#%s │ %s", tag, filename),
                  tag = tag,
                  file = loc.file,
                  pos = { loc.line, 0 },
                })
              end
            end

            table.sort(items, function(a, b)
              if a.tag == b.tag then
                return a.file < b.file
              end
              return a.tag < b.tag
            end)

            return items
          end

          vim.notify("Scanning vault for tags...", vim.log.levels.INFO)
          local items = get_tags()

          if #items == 0 then
            vim.notify("No tags found in vault", vim.log.levels.INFO)
            return
          end

          Snacks.picker.pick({
            source = "obsidian-tags",
            items = items,
            title = string.format("Obsidian Tags (%d results)", #items),
            preview = "file",
          })
        end,
        desc = "Search Obsidian tags",
      },
      {
        "<leader>ob",
        function()
          local vault_dir = VAULT_DIR
          local current_file = vim.fn.expand("%:p")
          local current_name = vim.fn.expand("%:t:r")

          local function get_backlinks()
            local backlinks = {}
            local files = vim.fn.glob(vault_dir .. "**/*.md", false, true)

            local current_name_lower = current_name:lower()
            local current_name_pattern = vim.pesc(current_name_lower)

            for _, file in ipairs(files) do
              if file ~= current_file then
                local lines = vim.fn.readfile(file)
                for i, line in ipairs(lines) do
                  local line_lower = line:lower()
                  if
                    line_lower:match("%[%[" .. current_name_pattern .. "%]%]")
                    or line_lower:match("%[%[" .. current_name_pattern .. "|[^%]]*%]%]")
                  then
                    local filename = vim.fn.fnamemodify(file, ":t:r")
                    local context = line:gsub("^%s+", ""):sub(1, 80)
                    table.insert(backlinks, {
                      text = string.format("%s:%d %s", filename, i, context),
                      file = file,
                      pos = { i, 0 },
                    })
                  end
                end
              end
            end

            return backlinks
          end

          local items = get_backlinks()

          if #items == 0 then
            vim.notify("No backlinks found for " .. current_name, vim.log.levels.INFO)
            return
          end

          Snacks.picker.pick({
            source = "obsidian-backlinks",
            items = items,
            title = "Backlinks to " .. current_name,
            preview = "file",
          })
        end,
        desc = "Find backlinks to current note",
      },
      {
        "<leader>ol",
        function()
          local vault_dir = VAULT_DIR
          local current_file = vim.fn.expand("%:p")

          if vim.fn.filereadable(current_file) == 0 then
            vim.notify("No file open or file not saved", vim.log.levels.WARN)
            return
          end

          local lines = vim.fn.readfile(current_file)

          local function get_outgoing_links()
            local links = {}
            local seen = {}

            for i, line in ipairs(lines) do
              for link in line:gmatch("%[%[([^|%]]+)") do
                if not seen[link] then
                  seen[link] = true
                  local target_files = vim.fn.glob(vault_dir .. "**/" .. link .. ".md", false, true)
                  local target_file = target_files[1]
                  if target_file then
                    table.insert(links, {
                      text = string.format("[[%s]] (line %d)", link, i),
                      file = target_file,
                      pos = { 1, 0 },
                      link = link,
                    })
                  else
                    table.insert(links, {
                      text = string.format("[[%s]] (line %d) [not found]", link, i),
                      file = current_file,
                      pos = { i, 0 },
                      link = link,
                    })
                  end
                end
              end
            end

            return links
          end

          local items = get_outgoing_links()

          if #items == 0 then
            vim.notify("No outgoing links found", vim.log.levels.INFO)
            return
          end

          Snacks.picker.pick({
            source = "obsidian-outgoing",
            items = items,
            title = "Outgoing links",
            preview = "file",
          })
        end,
        desc = "Find outgoing links from current note",
      },
      {
        "<leader>mm",
        function()
          require("helpers.mermaid_render").render_float()
        end,
        desc = "Render mermaid fence (mmdflux ASCII)",
      },
    },
    ---@module 'render-markdown'
    ---@type render.md.UserConfig
    opts = {
      render_modes = true,
      custom_handlers = {
        markdown = {
          extends = true,
          parse = require("helpers.markdown_markers").parse,
        },
      },
      win_options = {
        concealcursor = { default = "nvic", rendered = "nvic" },
      },
      anti_conceal = {
        enabled = false,
      },
      checkbox = {
        enabled = true,
        position = "inline",
        unchecked = {
          icon = "󰄱",
          highlight = "RenderMarkdownUnchecked",
          scope_highlight = nil,
        },
        checked = {
          icon = "󰱒",
          highlight = "RenderMarkdownChecked",
          scope_highlight = nil,
        },
        custom = {
          todo = { raw = "[-]", rendered = "󰥔", highlight = "RenderMarkdownTodo", scope_highlight = nil },
          unchecked = { raw = "[ ]", rendered = "󰄱", highlight = "RenderMarkdownUnchecked", scope_highlight = nil },
          checked = { raw = "[x]", rendered = "󰱒", highlight = "RenderMarkdownChecked", scope_highlight = nil },
          checked_upper = { raw = "[X]", rendered = "󰱒", highlight = "RenderMarkdownChecked", scope_highlight = nil },
        },
      },
      code = {
        enabled = true,
        render_modes = false,
        sign = true,
        style = "full",
        position = "left",
        language_pad = 0,
        language_name = true,
        disable_background = { "diff" },
        width = "full",
        left_margin = 0,
        left_pad = 0,
        right_pad = 0,
        min_width = 0,
        border = "thin",
        above = "▄",
        below = "▀",
        highlight = "RenderMarkdownCode",
        highlight_language = nil,
        inline_pad = 0,
        highlight_inline = "RenderMarkdownCodeInline",
      },
      heading = {
        enabled = true,
        render_modes = false,
        sign = false,
        setext = false,
        icons = { "󰲡 ", "󰲣 ", "󰲥 ", "󰲧 ", "󰲩 ", "󰲫 " },
        position = "overlay",
        signs = { "󰫎 " },
        width = "full",
        left_margin = 0,
        left_pad = 0,
        right_pad = 0,
        min_width = 0,
        border = false,
        border_virtual = false,
        border_prefix = false,
        above = "▄",
        below = "▀",
        backgrounds = {
          "RenderMarkdownH1Bg",
          "RenderMarkdownH2Bg",
          "RenderMarkdownH3Bg",
          "RenderMarkdownH4Bg",
          "RenderMarkdownH5Bg",
          "RenderMarkdownH6Bg",
        },
        foregrounds = {
          "RenderMarkdownH1",
          "RenderMarkdownH2",
          "RenderMarkdownH3",
          "RenderMarkdownH4",
          "RenderMarkdownH5",
          "RenderMarkdownH6",
        },
        custom = {},
      },
      link = {
        enabled = true,
        render_modes = false,
        footnote = {
          superscript = true,
          prefix = "",
          suffix = "",
        },
        image = "󰥶 ",
        email = "󰀓 ",
        hyperlink = "󰌹 ",
        highlight = "RenderMarkdownLink",
        wiki = {
          icon = "󱗖 ",
          body = function()
            return nil
          end,
          highlight = "RenderMarkdownWikiLink",
        },
        custom = {
          web = { pattern = "^http", icon = "󰖟 " },
          notion = { pattern = "notion%.", icon = " " },
          drive = { pattern = "drive%.google%.com", icon = "󰊶 " },
          docs = { pattern = "docs%.google%.com", icon = "󰊶 " },
          discord = { pattern = "discord%.com", icon = "󰙯 " },
          github = { pattern = "github%.com", icon = "󰊤 " },
          gitlab = { pattern = "gitlab%.com", icon = "󰮠 " },
          google = { pattern = "google%.com", icon = "󰊭 " },
          neovim = { pattern = "neovim%.io", icon = " " },
          reddit = { pattern = "reddit%.com", icon = "󰑍 " },
          stackoverflow = { pattern = "stackoverflow%.com", icon = "󰓌 " },
          wikipedia = { pattern = "wikipedia%.org", icon = "󰖬 " },
          youtube = { pattern = "youtube%.com", icon = "󰗃 " },
        },
      },
      quote = {
        enabled = true,
        render_modes = false,
        icon = "▋",
        repeat_linebreak = false,
        highlight = "RenderMarkdownQuote",
      },
    },
  },

  {
    "iamcco/markdown-preview.nvim",
    init = function()
      local css_dir = vim.fn.stdpath("config") .. "/markdown-preview"
      vim.g.mkdp_theme = "dark"
      vim.g.mkdp_markdown_css = css_dir .. "/gruvbox-material.css"
      vim.g.mkdp_highlight_css = css_dir .. "/gruvbox-highlight.css"
    end,
  },
}
