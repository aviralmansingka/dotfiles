require("config.indent")

pcall(vim.api.nvim_del_augroup_by_name, "lazyvim_highlight_yank")
vim.api.nvim_create_autocmd("TextYankPost", {
  group = vim.api.nvim_create_augroup("highlight_yank", { clear = true }),
  callback = function()
    local hl = vim.hl or vim.highlight
    if hl.on_yank then
      hl.on_yank()
    else
      hl.hl_op()
    end
  end,
})

vim.opt.autoread = true

local on_disk = vim.api.nvim_create_augroup("autoread_changed_on_disk", { clear = true })

local loaded_at = {}

local function file_mtime(path)
  local stat = vim.uv.fs_stat(path)
  if not stat then
    return nil
  end
  return stat.mtime.sec * 1000000000 + (stat.mtime.nsec or 0)
end

local function insert_mode()
  return vim.api.nvim_get_mode().mode:sub(1, 1) == "i"
end

local function reload_blocked()
  if vim.fn.getcmdwintype() ~= "" then
    return true
  end
  return vim.fn.reg_recording() ~= "" or vim.fn.reg_executing() ~= ""
end

--- @param buf integer
--- @return boolean reloaded
local function reload_if_changed(buf)
  if not vim.api.nvim_buf_is_loaded(buf) then
    return false
  end
  if vim.bo[buf].buftype ~= "" then
    return false
  end
  if vim.bo[buf].modified then
    return false
  end
  local name = vim.api.nvim_buf_get_name(buf)
  if name == "" then
    return false
  end
  local mtime = file_mtime(name)
  if mtime == nil then
    loaded_at[buf] = nil
    return false
  end
  if mtime == loaded_at[buf] then
    return false
  end
  if loaded_at[buf] == nil then
    loaded_at[buf] = mtime
    return false
  end
  vim.api.nvim_buf_call(buf, function()
    vim.cmd("silent! noautocmd keepalt keepjumps edit!")
  end)
  loaded_at[buf] = file_mtime(name)
  return true
end

local function check(buf)
  if reload_blocked() then
    return
  end
  if insert_mode() and buf == vim.api.nvim_get_current_buf() then
    return
  end
  if reload_if_changed(buf) then
    vim.notify(
      "Reloaded " .. vim.fn.fnamemodify(vim.api.nvim_buf_get_name(buf), ":~:.") .. " (changed on disk)",
      vim.log.levels.INFO
    )
  end
end

local function check_all(skip)
  for _, buf in ipairs(vim.api.nvim_list_bufs()) do
    if buf ~= skip then
      check(buf)
    end
  end
end

vim.api.nvim_create_autocmd({ "FocusGained", "TermLeave" }, {
  group = on_disk,
  callback = function()
    check_all()
  end,
})

vim.api.nvim_create_autocmd("BufEnter", {
  group = on_disk,
  callback = function(args)
    check(args.buf)
  end,
})

vim.api.nvim_create_autocmd("CursorHold", {
  group = on_disk,
  callback = function(args)
    check(args.buf)
  end,
})

vim.api.nvim_create_autocmd("CursorHoldI", {
  group = on_disk,
  callback = function(args)
    check_all(args.buf)
  end,
})

vim.api.nvim_create_autocmd("BufWritePost", {
  group = on_disk,
  callback = function(args)
    check_all(args.buf)
  end,
})

vim.api.nvim_create_autocmd({ "BufReadPost", "BufWritePost" }, {
  group = on_disk,
  callback = function(args)
    local name = vim.api.nvim_buf_get_name(args.buf)
    loaded_at[args.buf] = (name ~= "" and file_mtime(name)) or nil
  end,
})

vim.api.nvim_create_autocmd({ "BufDelete", "BufWipeout" }, {
  group = on_disk,
  callback = function(args)
    loaded_at[args.buf] = nil
  end,
})

vim.api.nvim_create_autocmd("FileType", {
  group = vim.api.nvim_create_augroup("markdown_no_soft_wrap", { clear = true }),
  pattern = "markdown",
  callback = function()
    vim.wo.wrap = false
  end,
})
