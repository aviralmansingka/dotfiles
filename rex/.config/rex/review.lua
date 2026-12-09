local notes = require("notes")

if type(notes) ~= "table" or notes.bounds_for == nil then
  error("rex/review.lua needs rex/notes.lua to return its card helpers", 0)
end

local terminal = "com.superlogical.terminal.shell"

local LABEL = "tuicr"

local COMMAND = { "tuicr", "tui", "--working-tree" }

local function open_view(session_id)
  local view, err = rex.session.view{ session_id = session_id }
  if view == nil then error(err, 0) end
  return view
end

local function active_window(view)
  for _, window in ipairs(view.windows or {}) do
    if window.window_id == view.active_window_id then return window end
  end
  return nil
end

local function the_active_window(view)
  local window = active_window(view)
  if window == nil then error("no active window", 0) end
  return window
end

local function holds_review(layer)
  if layer.kind ~= "floating" then return false end
  for _, block in ipairs(layer.blocks or {}) do
    if block.label == LABEL then return true end
  end
  return false
end

local function find_reviews(view, window)
  local mine, elsewhere
  for _, win in ipairs(view.windows or {}) do
    for _, layer in ipairs(win.layers or {}) do
      if holds_review(layer) then
        if win.window_id == window.window_id then
          mine = layer
        else
          elsewhere = win
        end
      end
    end
  end
  return mine, elsewhere
end

local function minimize_layer(session_id, layer_id)
  local r, err = rex.session.set_layer_state{
    session_id = session_id,
    layer_id = layer_id,
    state = "minimized",
  }
  if r == nil then error(err, 0) end
  return "minimized"
end

local function restore_layer(session_id, layer_id)
  local r, err = rex.session.set_layer_state{
    session_id = session_id,
    layer_id = layer_id,
    state = "normal",
    focus = true,
  }
  if r == nil then error(err, 0) end
  return "normal"
end

local function toggle_review(session_id, layer)
  if layer.state == "minimized" then
    return restore_layer(session_id, layer.layer_id)
  end
  return minimize_layer(session_id, layer.layer_id)
end

local function toplevel(dir)
  if type(dir) ~= "string" or dir == "" then return nil end
  local r, err = rex.exec({ "git", "-C", dir, "rev-parse", "--show-toplevel" })
  if r == nil then
    rex.log("warn", "tuicr_float: git could not be read: " .. tostring(err))
    return nil
  end
  if (r.exit_code or 0) ~= 0 then return nil end
  local top = (r.stdout or ""):gsub("%s+$", "")
  if top == "" then return nil end
  return top
end

local function say(message) rex.log("warn", "tuicr_float: " .. message) end

local function report_elsewhere(window)
  local label = window.label
  if label == nil or label == "" then label = "another tab" end
  say(("the review is already open in %q; switch to that tab to reach it"):format(label))
  return { layer_id = nil, window = label }
end

local function open_review(session_id, window, target)
  local options = {
    command = COMMAND,
    size = { columns = notes.CARD_W, rows = notes.CARD_H },
  }
  if target.cwd ~= nil then options.cwd = target.cwd end

  local layer, err = rex.session.new_layer{
    session_id = session_id,
    window_id = window.window_id,
    bounds = notes.bounds_for(session_id, notes.CARD_W, notes.CARD_H),
    focus = true,
    layout = rex.layout.block{
      flavor = terminal,
      label = LABEL,
      options = options,
    },
  }
  if layer == nil then error(err, 0) end
  return layer
end

return function(deps)
  local block_cwd = deps and deps.block_cwd
  if type(block_cwd) ~= "function" then
    error("rex/review.lua needs block_cwd from init.lua", 0)
  end

  local function review_target(session_id, block_id)
    local cwd = block_cwd(session_id, block_id)
    local repo = toplevel(cwd)
    if repo ~= nil then return { repo = repo, cwd = repo } end
    if cwd == nil then
      say("the focused block reports no directory; opening the review in Rex's default directory")
    else
      say(("%s is not in a git repository; opening the review there"):format(cwd))
    end
    return { repo = nil, cwd = cwd }
  end

  rex.action{
    name = "tuicr_float",
    title = "Review the Change",
    description = "Open the tuicr review of the focused block's change, or hide and restore its layer.",
    category = "Panes",
    run = function(ctx, args)
      local session_id = ctx.session_id or rex.session_id
      local view = open_view(session_id)
      local window = the_active_window(view)

      local mine, elsewhere = find_reviews(view, window)
      if mine == nil and elsewhere ~= nil then return report_elsewhere(elsewhere) end
      if mine ~= nil then
        return { layer_id = mine.layer_id, state = toggle_review(session_id, mine) }
      end

      local target = review_target(session_id, ctx.block_id or window.focused_block_id)
      local layer = open_review(session_id, window, target)
      return { layer_id = layer.layer_id, state = "normal", repo = target.repo, cwd = target.cwd }
    end,
  }

  rex.bind("cmd+shift+r", "tuicr_float")
end
