local function html_to_markdown(text)
  if not text or not text:find("<") then
    return text
  end

  text = text:gsub("<br%s*/?>", "\n")
  text = text:gsub("<hr%s*/?>", "---")

  text = text:gsub('<a[^>]-href="([^"]*)"[^>]*>%s*<img[^>]-alt="([^"]*)"[^>]*/?>%s*</a>', "[%2](%1)")

  text = text:gsub('<a[^>]-href="([^"]*)"[^>]*>(.-)</a>', "[%2](%1)")

  text = text:gsub('<img[^>]-alt="([^"]*)"[^>]*/?>',"%1")

  text = text:gsub("<strong>(.-)</strong>", "**%1**")
  text = text:gsub("<b>(.-)</b>", "**%1**")

  text = text:gsub("<em>(.-)</em>", "*%1*")
  text = text:gsub("<i>(.-)</i>", "*%1*")

  text = text:gsub("<code>(.-)</code>", "`%1`")

  for level = 1, 6 do
    local hashes = string.rep("#", level)
    text = text:gsub("<h" .. level .. "[^>]*>(.-)</h" .. level .. ">", hashes .. " %1")
  end

  text = text:gsub("<p[^>]*>(.-)</p>", "%1\n")

  text = text:gsub("<summary>(.-)</summary>", "**%1**")

  for _, tag in ipairs({ "details", "div", "span", "table", "thead", "tbody", "tr", "t" .. "d", "th", "ul", "ol", "li", "section", "nav", "header", "footer" }) do
    text = text:gsub("<" .. tag .. "[^>]*>", "")
    text = text:gsub("</" .. tag .. ">", "")
  end

  text = text:gsub("<[^>]+>", "")

  local entities = {
    ["&amp;"] = "&",
    ["&lt;"] = "<",
    ["&gt;"] = ">",
    ["&quot;"] = '"',
    ["&#39;"] = "'",
    ["&apos;"] = "'",
    ["&nbsp;"] = " ",
  }
  for entity, char in pairs(entities) do
    text = text:gsub(entity, char)
  end

  return text
end

local function smart_entry()
  require("octo.reviews").start_or_resume_review()
end

local function unify_review_view()
  local reviews = require("octo.reviews")
  local layout = reviews.get_current_layout()
  if not layout then
    vim.notify("Not in an Octo review", vim.log.levels.WARN)
    return
  end

  local right_winid = layout.right_winid
  if not right_winid or not vim.api.nvim_win_is_valid(right_winid) then
    vim.notify("Octo right pane is gone — re-enter the review", vim.log.levels.WARN)
    return
  end
  local right_buf = vim.api.nvim_win_get_buf(right_winid)

  if layout._unified_active then
    vim.api.nvim_set_current_win(right_winid)
    pcall(vim.cmd, "Gitsigns change_base")

    vim.cmd("leftabove vsp")
    layout.left_winid = vim.api.nvim_get_current_win()

    local file = layout:get_current_file()
    if file then
      layout:set_current_file(file)
    end

    layout._unified_active = false
    vim.notify("Octo: restored split view", vim.log.levels.INFO)
    return
  end

  local base_ref = layout.left and layout.left.commit
  if not base_ref then
    vim.notify("Octo: no base SHA on layout.left — cannot set gitsigns base", vim.log.levels.WARN)
    return
  end

  vim.cmd("diffoff!")

  if layout.left_winid and vim.api.nvim_win_is_valid(layout.left_winid) then
    pcall(vim.api.nvim_win_close, layout.left_winid, true)
  end

  vim.api.nvim_set_current_win(right_winid)

  pcall(vim.cmd, "Gitsigns attach")
  pcall(vim.cmd, "Gitsigns change_base " .. base_ref)
  pcall(vim.cmd, "Gitsigns refresh")

  layout._unified_active = true
  vim.notify("Octo: unified view (gitsigns base=" .. base_ref:sub(1, 7) .. ")", vim.log.levels.INFO)
end

local function prompt_author()
  vim.ui.input({ prompt = "Author handle: " }, function(input)
    if input and input ~= "" then
      vim.cmd("Octo pr search author:" .. input .. " state:open")
    end
  end)
end

local function open_browser_and_copy()
  local utils = require("octo.utils")
  local navigation = require("octo.navigation")

  local buffer = utils.get_current_buffer()
  if buffer and buffer:isPullRequest() then
    local remote = utils.get_remote_host() or "github.com"
    local url = string.format("https://%s/%s/pull/%d", remote, buffer.repo, buffer.number)
    utils.copy_url(url)
    navigation.open_in_browser("pull_request", buffer.repo, buffer.number)
    return
  end

  vim.system({ "gh", "pr", "view", "--json", "url", "-q", ".url" }, { text = true }, function(result)
    vim.schedule(function()
      if result.code ~= 0 or not result.stdout or result.stdout == "" then
        utils.error("no PR found for current context")
        return
      end
      local url = (result.stdout):gsub("%s+$", "")
      utils.copy_url(url)
      navigation.open_in_browser_raw(url)
    end)
  end)
end

return {
  "pwntester/octo.nvim",
  keys = {
    { "<leader>gi", false },
    { "<leader>gI", false },
    { "<leader>gp", false },
    { "<leader>gP", false },
    { "<leader>gr", false },
    { "<leader>gS", false },
    { "<leader>O",  "",                                                                 desc = "+octo" },
    { "<leader>OO", smart_entry,                                                        desc = "Smart entry (review/list)" },
    { "<leader>Op", "<cmd>Octo pr list<CR>",                                            desc = "PR list" },
    { "<leader>OP", "<cmd>Octo pr search<CR>",                                          desc = "PR search" },
    { "<leader>Om", "<cmd>Octo pr search author:@me state:open<CR>",                    desc = "My PRs" },
    { "<leader>Or", function() require("plugins.octo.pr_review_picker").open() end,    desc = "PRs to review + assigned (incl. merged <1w)" },
    { "<leader>OA", prompt_author,                                                      desc = "PRs by author..." },
    { "<leader>OT", function() require("plugins.octo.threads_picker").open() end,       desc = "Threads picker" },
    { "<leader>Oc", "<cmd>Octo pr checkout<CR>",                                        desc = "Checkout PR" },
    { "<leader>OC", "<cmd>Octo pr create<CR>",                                          desc = "Create PR from current branch" },
    { "<leader>Ob", open_browser_and_copy,                                              desc = "Open PR in browser + copy URL" },
    { "<localleader>u", unify_review_view, desc = "unify review view (drop left, gitsigns the right)" },
    { "<localleader>cn", function() require("plugins.octo.comment_templates").compose("nit") end, mode = { "n", "x" }, desc = "nit comment" },
    { "<localleader>cq", function() require("plugins.octo.comment_templates").compose("q")   end, mode = { "n", "x" }, desc = "question comment" },
    { "<localleader>cb", function() require("plugins.octo.comment_templates").compose("b")   end, mode = { "n", "x" }, desc = "blocker comment" },
    { "<localleader>c+", function() require("plugins.octo.comment_templates").compose("+")   end, mode = { "n", "x" }, desc = "praise comment" },
  },
  opts = {
    default_to_projects_v2 = false,
    use_local_fs = true,
    picker_config = {
      mappings = {
        open_in_browser = { lhs = "<leader>gO", desc = "open in browser" },
      },
    },
    mappings = {
      review_diff = {
        toggle_viewed = { lhs = "<localleader><space>", desc = "toggle viewed + next unviewed" },
      },
      file_panel = {
        toggle_viewed = { lhs = "<localleader><space>", desc = "toggle viewed + next unviewed" },
      },
    },
  },
  config = function(_, opts)
    require("octo").setup(opts)

    do
      local octo_mappings = require("octo.mappings")
      if not octo_mappings._toggle_viewed_chained then
        octo_mappings._toggle_viewed_chained = true
        local orig_toggle_viewed = octo_mappings.toggle_viewed
        octo_mappings.toggle_viewed = function()
          orig_toggle_viewed()
          local layout = require("octo.reviews").get_current_layout()
          if layout then
            layout:select_next_unviewed_file()
          end
        end
      end
    end

    vim.api.nvim_create_autocmd("BufWinEnter", {
      group = vim.api.nvim_create_augroup("OctoRightPaneEditable", { clear = true }),
      callback = function(args)
        local ok, props = pcall(vim.api.nvim_buf_get_var, args.buf, "octo_diff_props")
        if not ok or not props or props.split ~= "RIGHT" then
          return
        end
        if vim.api.nvim_buf_get_name(args.buf):match("^octo://") then
          return
        end
        vim.bo[args.buf].modifiable = true
      end,
    })

    local queries = require("octo.gh.queries")
    queries.pull_requests = [[
query(
  $owner: String!,
  $name: String!,
  $base_ref_name: String,
  $head_ref_name: String,
  $labels: [String!],
  $states: [PullRequestState!],
  $order_by: IssueOrder,
  $endCursor: String,
) {
  repository(owner: $owner, name: $name) {
    pullRequests(
      first: 100,
      after: $endCursor,
      baseRefName: $base_ref_name,
      headRefName: $head_ref_name,
      labels: $labels,
      states: $states,
      orderBy: $order_by,
    ) {
      nodes {
        __typename
        number
        title
        url
        repository { nameWithOwner }
        headRefName
        isDraft
        state
        author { login }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
]]

    do
      local octo_utils = require("octo.utils")
      local orig_in_pr_branch = octo_utils.in_pr_branch
      octo_utils.in_pr_branch = function(pr)
        if orig_in_pr_branch(pr) then
          return true
        end
        if not pr or not pr.head_ref_name then
          return false
        end
        local current = vim.fn.system("git rev-parse --abbrev-ref HEAD"):gsub("%s+", "")
        if vim.v.shell_error ~= 0 then
          return false
        end
        if current ~= pr.head_ref_name then
          return false
        end
        if pr.head_repo and pr.repo and pr.head_repo:lower() ~= pr.repo:lower() then
          return false
        end
        return true
      end
    end

    local mutations = require("octo.gh.mutations")
    mutations.create_pr = mutations.create_pr:gsub(
      "baseRepository %{[^}]*%}",
      "%0\n      headRepository {\n        name\n        nameWithOwner\n      }",
      1
    )

    local snacks_provider = require("octo.pickers.snacks.provider")
    local original_pull_requests = snacks_provider.pull_requests

    snacks_provider.pull_requests = function(pr_opts)
      local Snacks = require("snacks")
      local original_pick = Snacks.picker.pick

      Snacks.picker.pick = function(pick_opts)
        if pick_opts.items then
          local max_number = -1
          for _, pull in ipairs(pick_opts.items) do
            if pull.number and pull.number > max_number then
              max_number = pull.number
            end
            local author = pull.author and pull.author.login or ""
            pull.text = string.format("#%d %s %s", pull.number, pull.title, author)
          end

          local utils = require("octo.utils")
          pick_opts.format = function(item, _)
            ---@type snacks.picker.Highlight[]
            local ret = {}
            ---@diagnostic disable-next-line: assign-type-mismatch
            ret[#ret + 1] = utils.get_icon({ kind = item.kind, obj = item })
            ret[#ret + 1] = { string.format("#%d", item.number), "Comment" }
            ret[#ret + 1] = { (" "):rep(#tostring(max_number) - #tostring(item.number) + 1) }
            ret[#ret + 1] = { item.title, "Normal" }
            local author = item.author and item.author.login or ""
            if author ~= "" then
              ret[#ret + 1] = { "  @" .. author, "Comment" }
            end
            return ret
          end
        end

        Snacks.picker.pick = original_pick
        return original_pick(pick_opts)
      end

      return original_pull_requests(pr_opts)
    end

    snacks_provider.picker.prs = snacks_provider.pull_requests

    local writers = require("octo.ui.writers")

    local original_write_body = writers.write_body_agnostic
    writers.write_body_agnostic = function(bufnr, body, line, viewer_can_update)
      body = html_to_markdown(body)
      return original_write_body(bufnr, body, line, viewer_can_update)
    end

    local original_write_comment = writers.write_comment
    writers.write_comment = function(bufnr, comment, kind, line)
      if comment and comment.body then
        comment.body = html_to_markdown(comment.body)
      end
      return original_write_comment(bufnr, comment, kind, line)
    end
  end,
}
