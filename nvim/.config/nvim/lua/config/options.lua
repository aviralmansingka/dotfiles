vim.opt.termguicolors = true

vim.env.PATH = vim.fn.stdpath("data") .. "/mason/bin:" .. vim.env.PATH

vim.g.loaded_node_provider = 0
vim.g.loaded_perl_provider = 0
vim.g.loaded_python3_provider = 0
vim.g.loaded_ruby_provider = 0
vim.opt.number = true
vim.opt.signcolumn = "yes:1"
vim.opt.numberwidth = 3

vim.opt.swapfile = false
vim.opt.shortmess:append("A")

vim.o.clipboard = "unnamedplus"

local function paste()
  return {
    vim.split(vim.fn.getreg(""), "\n"),
    vim.fn.getregtype(""),
  }
end

local function osc52_copy()
  if vim.env.TMUX or vim.env.TERM_PROGRAM == "rex" or (vim.env.REX_BLOCK or "") ~= "" then
    return true
  end
  if vim.env.SSH_TTY or vim.env.SSH_CONNECTION then
    return true
  end
  local providers = { "pbcopy", "win32yank.exe", "clip.exe" }
  if vim.env.WAYLAND_DISPLAY then
    table.insert(providers, "wl-copy")
  end
  if vim.env.DISPLAY then
    vim.list_extend(providers, { "xclip", "xsel" })
  end
  for _, provider in ipairs(providers) do
    if vim.fn.executable(provider) == 1 then
      return false
    end
  end
  return true
end

if osc52_copy() then
  vim.g.clipboard = {
    name = "OSC 52",
    copy = {
      ["+"] = require("vim.ui.clipboard.osc52").copy("+"),
      ["*"] = require("vim.ui.clipboard.osc52").copy("*"),
    },
    paste = {
      ["+"] = paste,
      ["*"] = paste,
    },
  }
end

local BP_ENABLE = "\27[?2004h"
local BP_DISABLE = "\27[?2004l"
local term_bp_mode = {}
local paste_buf = {}
local default_paste = vim.paste

do
  local original_termopen = vim.fn.termopen
  local original_jobstart = vim.fn.jobstart

  local function tracked_opts(opts)
    opts = vim.tbl_extend("force", {}, opts or {})
    local user_on_stdout = opts.on_stdout
    local tail = ""
    opts.on_stdout = function(job_id, data, event)
      if type(data) == "table" then
        local output = tail .. table.concat(data, "\n")
        local offset = 1
        while true do
          local enabled_at = output:find(BP_ENABLE, offset, true)
          local disabled_at = output:find(BP_DISABLE, offset, true)
          if enabled_at and (not disabled_at or enabled_at < disabled_at) then
            term_bp_mode[job_id] = true
            offset = enabled_at + #BP_ENABLE
          elseif disabled_at then
            term_bp_mode[job_id] = false
            offset = disabled_at + #BP_DISABLE
          else
            break
          end
        end

        tail = ""
        for length = math.min(#output, #BP_ENABLE - 1), 1, -1 do
          local suffix = output:sub(-length)
          if BP_ENABLE:sub(1, length) == suffix or BP_DISABLE:sub(1, length) == suffix then
            tail = suffix
            break
          end
        end
      end
      if type(user_on_stdout) == "function" then
        user_on_stdout(job_id, data, event)
      elseif user_on_stdout then
        vim.fn.call(user_on_stdout, { job_id, data, event }, opts)
      end
    end
    return opts
  end

  local function tracked_start(start, cmd, opts)
    local chan = start(cmd, tracked_opts(opts))
    if chan and chan ~= 0 then
      term_bp_mode[chan] = false
    end
    return chan
  end

  if original_termopen then
    vim.fn.termopen = function(cmd, opts)
      return tracked_start(original_termopen, cmd, opts)
    end
  end

  vim.fn.jobstart = function(cmd, opts)
    if type(opts) == "table" and opts.term == true then
      return tracked_start(original_jobstart, cmd, opts)
    end
    return original_jobstart(cmd, opts)
  end
end

vim.api.nvim_create_autocmd("TermOpen", {
  callback = function(args)
    local chan = vim.b[args.buf].terminal_job_id
    if chan then
      term_bp_mode[chan] = false
    end
  end,
})

vim.paste = function(lines, phase)
  if vim.bo.buftype == "terminal" and vim.b.terminal_job_id then
    local chan = vim.b.terminal_job_id
    local content
    if phase == -1 then
      content = table.concat(lines, "\n")
    else
      if phase == 1 then
        paste_buf = vim.deepcopy(lines)
      elseif #paste_buf > 0 and #lines > 0 then
        paste_buf[#paste_buf] = paste_buf[#paste_buf] .. lines[1]
        for i = 2, #lines do
          table.insert(paste_buf, lines[i])
        end
      else
        vim.list_extend(paste_buf, lines)
      end
      if phase == 3 then
        content = table.concat(paste_buf, "\n")
        paste_buf = {}
      end
    end

    if content then
      if term_bp_mode[chan] == true then
        content = "\27[200~" .. content .. "\27[201~"
      end
      vim.api.nvim_chan_send(chan, content)
    end
    return true
  end
  return default_paste(lines, phase)
end

vim.opt.jumpoptions = "stack"

vim.g.lazyvim_picker = "snacks"
vim.g.root_spec = { "cwd" }

vim.g.lazyvim_python_lsp = "basedpyright"

vim.g.lazyvim_check_order = false
