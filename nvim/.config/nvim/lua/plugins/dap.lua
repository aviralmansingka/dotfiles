local CALL_TYPES = {
  call_expression = true,
  call = true,
  function_call = true,
  method_call = true,
}
local EXPRESSION_TYPES = {
  identifier = true,
  field_identifier = true,
  property_identifier = true,
  selector_expression = true,
  member_expression = true,
  attribute = true,
  subscript_expression = true,
  index_expression = true,
  parenthesized_expression = true,
  binary_expression = true,
  interpreted_string_literal = true,
  string_literal = true,
  string = true,
  number_literal = true,
  number = true,
  integer = true,
  float = true,
  true_literal = true,
  false_literal = true,
  nil_literal = true,
  none_literal = true,
}

local function range_contains(node, row, col)
  if not node then
    return false
  end
  local sr, sc, er, ec = node:range()
  if row < sr or row > er then
    return false
  end
  if row == sr and col < sc then
    return false
  end
  if row == er and col > ec then
    return false
  end
  return true
end

local function expression_under_cursor()
  local cur_node = vim.treesitter.get_node()
  if not cur_node then
    return nil
  end
  local cursor_row, cursor_col = unpack(vim.api.nvim_win_get_cursor(0))
  cursor_row = cursor_row - 1

  local n = cur_node
  while n do
    if CALL_TYPES[n:type()] then
      local fn_field = n:field("function")
      local callee = (fn_field and fn_field[1]) or n:named_child(0)
      if range_contains(callee, cursor_row, cursor_col) then
        return n
      end
    end
    n = n:parent()
  end

  n = cur_node
  while n do
    if EXPRESSION_TYPES[n:type()] then
      return n
    end
    n = n:parent()
  end

  return nil
end

local STRINGIFY = {
  python = function(expr)
    return "str(" .. expr .. ")"
  end,
  go = function(expr)
    return expr
  end,
  delve = function(expr)
    return expr
  end,
  java = function(expr)
    return expr
  end,
}

local function find_repl_window()
  for _, win in ipairs(vim.api.nvim_list_wins()) do
    local buf = vim.api.nvim_win_get_buf(win)
    if vim.bo[buf].filetype == "dap-repl" then
      return win
    end
  end
  return nil
end

local dap_yank_stringify

local _eval_state = {
  last_expr = nil,
  hover_buf = nil,
  hover_win = nil,
  idle_timer = nil,
}

local function close_hover()
  if _eval_state.hover_win and vim.api.nvim_win_is_valid(_eval_state.hover_win) then
    pcall(vim.api.nvim_win_close, _eval_state.hover_win, true)
  end
  _eval_state.hover_buf = nil
  _eval_state.hover_win = nil
end

local function get_cursor_expression()
  if vim.bo.filetype == "dap-repl" then
    return nil
  end
  local node = expression_under_cursor()
  if not node then
    return nil
  end
  local text = vim.treesitter.get_node_text(node, 0)
  if not text or text == "" then
    return nil
  end
  return text
end

local function dap_eval_hover()
  local ok_dap, dap = pcall(require, "dap")
  if not ok_dap then
    return
  end
  local session = dap.session()
  if not session or not session.stopped_thread_id then
    return
  end

  if _eval_state.hover_buf and vim.api.nvim_get_current_buf() == _eval_state.hover_buf then
    return
  end

  local expression = get_cursor_expression()
  if not expression then
    return
  end

  if
    expression == _eval_state.last_expr
    and _eval_state.hover_win
    and vim.api.nvim_win_is_valid(_eval_state.hover_win)
  then
    return
  end
  _eval_state.last_expr = expression

  local frame_id = session.current_frame and session.current_frame.id
  session:request("evaluate", {
    expression = expression,
    frameId = frame_id,
    context = "repl",
  }, function(err, response)
    vim.schedule(function()
      close_hover()

      local body = {}
      if err then
        body[1] = "Error: " .. (err.message or vim.inspect(err))
      else
        local result = (response and response.result) or "(no result)"
        for line in (result .. "\n"):gmatch("([^\n]*)\n") do
          table.insert(body, line)
        end
        while #body > 0 and body[#body] == "" do
          body[#body] = nil
        end
        if #body == 0 then
          body = { "(no result)" }
        end
      end

      local fb, fw = vim.lsp.util.open_floating_preview(body, "", {
        border = "rounded",
        wrap = true,
        max_width = 100,
        max_height = 20,
        focusable = true,
        close_events = { "CursorMoved", "CursorMovedI", "InsertEnter", "BufLeave" },
      })
      _eval_state.hover_buf = fb
      _eval_state.hover_win = fw

      if fb then
        vim.keymap.set("n", "<localleader>y", function()
          dap_yank_stringify()
        end, { buffer = fb, desc = "DAP: Yank stringified value" })
        vim.keymap.set("n", "q", close_hover, { buffer = fb, desc = "DAP: Close eval hover" })
        vim.keymap.set("n", "<Esc>", close_hover, { buffer = fb, desc = "DAP: Close eval hover" })
      end
    end)
  end)
end

local function dap_eval_repl_split()
  local ok_dap, dap = pcall(require, "dap")
  if not ok_dap then
    return
  end
  local session = dap.session()
  if not session or not session.stopped_thread_id then
    vim.notify("DAP: no paused session", vim.log.levels.WARN)
    return
  end

  local expression = get_cursor_expression()
  if not expression then
    return
  end
  _eval_state.last_expr = expression

  local prev_win = vim.api.nvim_get_current_win()
  if not find_repl_window() then
    dap.repl.open({ height = 10 })
  end
  dap.repl.execute(expression)
  if vim.api.nvim_win_is_valid(prev_win) then
    vim.api.nvim_set_current_win(prev_win)
  end
end

dap_yank_stringify = function()
  local ok_dap, dap = pcall(require, "dap")
  if not ok_dap then
    return
  end
  local session = dap.session()
  if not session or not session.stopped_thread_id then
    vim.notify("DAP: no paused session", vim.log.levels.WARN)
    return
  end
  if not _eval_state.last_expr then
    vim.notify("DAP: no expression tracked yet — evaluate one first", vim.log.levels.WARN)
    return
  end

  local typ = session.config and session.config.type
  local stringify = STRINGIFY[typ] or function(e)
    return e
  end
  local wrapped = stringify(_eval_state.last_expr)

  local frame_id = session.current_frame and session.current_frame.id
  session:request("evaluate", {
    expression = wrapped,
    frameId = frame_id,
    context = "clipboard",
  }, function(err, response)
    vim.schedule(function()
      if err then
        vim.notify("DAP yank error: " .. (err.message or vim.inspect(err)), vim.log.levels.ERROR)
        return
      end
      local result = (response and response.result) or ""
      vim.fn.setreg("+", result)
      vim.fn.setreg('"', result)
      local preview = #result > 80 and (result:sub(1, 80) .. "...") or result
      vim.notify("Yanked: " .. preview)
    end)
  end)
end

local AUTO_TRIGGER_FILETYPES = { python = true, go = true, java = true }
local function reset_idle_timer()
  if _eval_state.idle_timer then
    _eval_state.idle_timer:stop()
    _eval_state.idle_timer:close()
    _eval_state.idle_timer = nil
  end
end

local _idle_group = vim.api.nvim_create_augroup("dap_eval_idle", { clear = true })
vim.api.nvim_create_autocmd({ "CursorMoved", "BufEnter", "InsertEnter", "WinEnter" }, {
  group = _idle_group,
  callback = function()
    reset_idle_timer()
    if not AUTO_TRIGGER_FILETYPES[vim.bo.filetype] then
      return
    end
    if not package.loaded["dap"] then
      return
    end

    _eval_state.idle_timer = vim.uv.new_timer()
    _eval_state.idle_timer:start(
      2000,
      0,
      vim.schedule_wrap(function()
        reset_idle_timer()
        if not AUTO_TRIGGER_FILETYPES[vim.bo.filetype] then
          return
        end
        local sess = require("dap").session()
        if not sess or not sess.stopped_thread_id then
          return
        end
        dap_eval_hover()
      end)
    )
  end,
})

vim.api.nvim_create_autocmd("FileType", {
  group = _idle_group,
  pattern = "dap-repl",
  callback = function(args)
    vim.keymap.set("n", "<localleader>y", function()
      dap_yank_stringify()
    end, { buffer = args.buf, desc = "DAP: Yank stringified value" })
  end,
})

return {
  {
    "rcarriga/nvim-dap-ui",
    optional = true,
    opts = {
      icons = { expanded = "▾", collapsed = "▸", current_frame = "*" },
      controls = {
        icons = {
          pause = "⏸",
          play = "▶",
          step_into = "⏎",
          step_over = "⏭",
          step_out = "⏮",
          step_back = "b",
          run_last = "▶▶",
          terminate = "⏹",
          disconnect = "⏏",
        },
      },
    },
  },

  {
  "mfussenegger/nvim-dap",
  dependencies = {
    "rcarriga/nvim-dap-ui",
    "nvim-neotest/nvim-nio",
    "mason-org/mason.nvim",
    "jay-babu/mason-nvim-dap.nvim",
    "mfussenegger/nvim-dap-python",
    {
      "theHamsta/nvim-dap-virtual-text",
      enabled = false,
    },
  },
  keys = {
    {
      "<localleader>b",
      function()
        require("dap").toggle_breakpoint()
      end,
      desc = "Debug: Toggle Breakpoint",
    },
    {
      "<localleader>c",
      function()
        require("dap").continue({})
      end,
      desc = "Debug: (C)ontinue",
    },
    {
      "<localleader>s",
      function()
        require("dap").step_into()
      end,
      desc = "Debug: (S)tep Into",
    },
    {
      "<localleader>d",
      function()
        require("dap").step_over()
      end,
      desc = "Debug: Step (D)own (Next)",
    },
    {
      "<localleader>B",
      function()
        require("dap").step_back()
      end,
      desc = "Debug: Step (B)ack",
    },
    {
      "<localleader>a",
      function()
        require("dap").step_out()
      end,
      desc = "Debug: Step out",
    },
    {
      "<localleader>q",
      function()
        require("dap").close()
      end,
      desc = "Debug: (Q)uit",
    },
    {
      "<leader>dt",
      function()
        require("dapui").toggle()
      end,
      desc = "Debug: Toggle UI",
    },
    {
      "<localleader>r",
      function()
        dap_eval_repl_split()
      end,
      desc = "Debug: Eval expression in REPL split",
    },
    {
      "<leader>dl",
      function()
        local session = require("dap").session()
        if not session then
          vim.notify("Debug logs: no active DAP session", vim.log.levels.INFO)
          return
        end
        local typ = (session.config and session.config.type) or "go"
        local cache = vim.fn.stdpath("cache")
        local stdout = cache .. "/dap-" .. typ .. "-stdout.log"
        local stderr = cache .. "/dap-" .. typ .. "-stderr.log"

        for _, b in ipairs(vim.api.nvim_list_bufs()) do
          local name = vim.api.nvim_buf_get_name(b)
          if name:match("dap%-stdout$") or name:match("dap%-stderr$") then
            pcall(vim.api.nvim_buf_delete, b, { force = true })
          end
        end

        vim.cmd("botright 15split")
        vim.cmd("terminal tail -n 200 -F " .. vim.fn.shellescape(stdout))
        vim.bo.bufhidden = "hide"
        vim.cmd("file dap-stdout")

        vim.cmd("vsplit")
        vim.cmd("terminal tail -n 200 -F " .. vim.fn.shellescape(stderr))
        vim.bo.bufhidden = "hide"
        vim.cmd("file dap-stderr")
        vim.cmd("close")

        vim.cmd("startinsert")
      end,
      desc = "Debug: Show Logs (stdout/stderr buffers, switch with L/H)",
    },
  },
  config = function()
    local dap = require("dap")
    local dapui = require("dapui")

    dap.listeners.after.event_initialized["dapui_config"] = nil
    dap.listeners.before.event_terminated["dapui_config"] = dapui.close
    dap.listeners.before.event_exited["dapui_config"] = dapui.close

    vim.fn.sign_define(
      "DapBreakpoint",
      { text = "●", texthl = "DapBreakpoint", linehl = "DapBreakpointLine", numhl = "DapBreakpointNum" }
    )
    vim.fn.sign_define(
      "DapBreakpointCondition",
      { text = "◐", texthl = "DapBreakpointCondition", linehl = "DapBreakpointLine", numhl = "DapBreakpointNum" }
    )
    vim.fn.sign_define("DapLogPoint", { text = "◆", texthl = "DapLogPoint", linehl = "", numhl = "" })
    vim.fn.sign_define(
      "DapStopped",
      { text = "→", texthl = "DapStopped", linehl = "DapStoppedLine", numhl = "DapStoppedNum" }
    )
    vim.fn.sign_define(
      "DapBreakpointRejected",
      { text = "○", texthl = "DapBreakpointRejected", linehl = "", numhl = "" }
    )
    vim.fn.sign_define(
      "DapException",
      { text = "❌", texthl = "DapException", linehl = "DapExceptionLine", numhl = "DapExceptionNum" }
    )

    vim.api.nvim_set_hl(0, "DapBreakpoint", { fg = "#d8a657" })
    vim.api.nvim_set_hl(0, "DapBreakpointLine", { bg = "#3c3110" })
    vim.api.nvim_set_hl(0, "DapBreakpointNum", { fg = "#d8a657" })
    vim.api.nvim_set_hl(0, "DapBreakpointCondition", { fg = "#fabd2f" })
    vim.api.nvim_set_hl(0, "DapStopped", { fg = "#7daea3" })
    vim.api.nvim_set_hl(0, "DapStoppedLine", { bg = "#1f2c2e" })
    vim.api.nvim_set_hl(0, "DapStoppedNum", { fg = "#7daea3", bold = true })
    vim.api.nvim_set_hl(0, "DapLogPoint", { fg = "#89b482" })
    vim.api.nvim_set_hl(0, "DapBreakpointRejected", { fg = "#928374" })
    vim.api.nvim_set_hl(0, "DapException", { fg = "#ea6962" })
    vim.api.nvim_set_hl(0, "DapExceptionLine", { bg = "#3d1f1f" })
    vim.api.nvim_set_hl(0, "DapExceptionNum", { fg = "#ea6962", bold = true })
  end,
  },
}
