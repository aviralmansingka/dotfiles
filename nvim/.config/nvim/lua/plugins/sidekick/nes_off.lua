local M = {}

function M.apply()
  local config = require("sidekick.config")
  config.nes.enabled = false

  local commands = require("sidekick.commands").commands
  commands.nes = nil
  if type(commands.debug) == "table" then
    commands.debug.nes = nil
  end
end

return M
