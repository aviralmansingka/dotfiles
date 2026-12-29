local H = dofile(vim.fs.dirname(debug.getinfo(1, "S").source:sub(2)) .. "/harness.lua")
local root = H.setup()

H.run("clipboard_spec", function()
  vim.env.SSH_TTY = nil
  vim.env.SSH_CONNECTION = nil
  vim.env.TMUX = nil
  vim.env.REX_BLOCK = "block:editor"
  vim.env.TERM_PROGRAM = "rex"
  vim.env.WAYLAND_DISPLAY = nil
  vim.env.DISPLAY = nil
  local restore = H.replace(vim.fn, "executable", function(name)
    return name == "wl-copy" and 1 or 0
  end)
  dofile(root .. "/lua/config/options.lua")
  restore()
  H.eq(vim.o.clipboard, "unnamedplus", "yanks use the clipboard")
  H.eq(vim.g.clipboard.name, "OSC 52", "Rex uses OSC 52 even with wl-copy installed")
end)
