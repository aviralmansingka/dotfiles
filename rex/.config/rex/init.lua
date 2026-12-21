require("missions")

require("notes")

rex.bind("ctrl+a>h", "pane.focus.left")
rex.bind("ctrl+a>j", "pane.focus.down")
rex.bind("ctrl+a>k", "pane.focus.up")
rex.bind("ctrl+a>l", "pane.focus.right")

rex.bind("ctrl+a>shift+h", "client.tab.previous")
rex.bind("ctrl+a>shift+l", "client.tab.next")
rex.bind("ctrl+a>n", "client.tab.next")
rex.bind("ctrl+a>p", "client.tab.previous")
rex.bind("ctrl+a>c", "client.tab.new")

rex.bind("ctrl+a>shift+\\", "pane.split.right")
rex.bind("ctrl+a>-", "pane.split.down")

rex.bind("ctrl+a>z", "pane.zoom")
rex.bind("ctrl+a>x", "pane.close")

local function active_window(view)
  for _, window in ipairs(view.windows or {}) do
    if window.window_id == view.active_window_id then return window end
  end
  return nil
end

local function reported(session_id, block_id, method)
  local result = rex.call("block.method", {
    session_id = session_id,
    block_id = block_id,
    method = method,
  })
  return type(result) == "table" and result or {}
end

local function path_from_url(pwd)
  if type(pwd) ~= "string" or pwd == "" then return nil end
  if pwd:sub(1, 7) == "file://" then
    pwd = pwd:gsub("^file://[^/]*", "")
    pwd = pwd:gsub("%%(%x%x)", function(hex) return string.char(tonumber(hex, 16)) end)
  end
  if pwd == "" then return nil end
  return pwd
end

local function reported_cwd(session_id, block_id)
  return path_from_url(reported(session_id, block_id, "pwd").pwd)
end

local function process_cwd(session_id, block_id)
  local info = reported(session_id, block_id, "process")
  for _, proc in ipairs({ info.foreground, info.child }) do
    if type(proc) == "table" and type(proc.cwd) == "string" and proc.cwd ~= "" then
      return proc.cwd
    end
  end
  return nil
end

local function block_cwd(session_id, block_id)
  return reported_cwd(session_id, block_id) or process_cwd(session_id, block_id)
end

require("review"){ block_cwd = block_cwd }

require("tools"){ block_cwd = block_cwd }

rex.action{
  name = "open_nvim_here",
  title = "Open Neovim Here",
  description = "Split beside the focused block and start nvim in that block's directory.",
  category = "Panes",
  run = function(ctx)
    local session_id = ctx.session_id or rex.session_id
    local view, err = rex.session.view{ session_id = session_id }
    if view == nil then error(err, 0) end
    local window = active_window(view)
    if window == nil then error("no active window", 0) end
    local block_id = ctx.block_id or window.focused_block_id
    local cwd = block_cwd(session_id, block_id)
    local options = { command = { "nvim" } }
    if cwd ~= nil then options.cwd = cwd end
    local created, create_err = rex.call("session.new_split", {
      session_id = session_id,
      anchor_id = block_id,
      direction = "horizontal",
      side = "after",
      layout = {
        block = {
          flavor = "com.superlogical.terminal.shell",
          label = "nvim",
          options = options,
        },
      },
      focus = true,
    })
    if created == nil then error(create_err, 0) end
    return { block_id = created.block_ids and created.block_ids[1], cwd = cwd }
  end,
}
rex.bind("cmd+enter", "open_nvim_here")

rex.action{
  name = "layer_cycle",
  title = "Cycle Floating Layers",
  description = "Focus the next or previous floating layer and hide the rest.",
  category = "Panes",
  args = { direction = "string" },
  repeats = true,
  run = function(ctx, args)
    local session_id = ctx.session_id or rex.session_id
    local view, err = rex.session.view{ session_id = session_id }
    if view == nil then error(err, 0) end
    local window = active_window(view)
    if window == nil then error("no active window", 0) end
    local layers = {}
    for _, layer in ipairs(window.layers or {}) do
      if layer.kind == "floating" then layers[#layers + 1] = layer end
    end
    if #layers == 0 then return { count = 0 } end
    local current = nil
    for i, layer in ipairs(layers) do
      for _, block in ipairs(layer.blocks or {}) do
        if block.block_id == window.focused_block_id then current = i end
      end
    end
    local step = args.direction == "previous" and -1 or 1
    local target
    if current == nil then
      target = step > 0 and 1 or #layers
    else
      target = ((current - 1 + step) % #layers) + 1
    end
    local chosen = layers[target]
    for i, layer in ipairs(layers) do
      if i ~= target and layer.state ~= "minimized" then
        rex.session.set_layer_state{
          session_id = session_id,
          layer_id = layer.layer_id,
          state = "minimized",
        }
      end
    end
    local r, e = rex.session.set_layer_state{
      session_id = session_id,
      layer_id = chosen.layer_id,
      state = "normal",
      focus = true,
    }
    if r == nil then error(e, 0) end
    return { index = target, count = #layers, layer_id = chosen.layer_id }
  end,
}
rex.bind("cmd+shift+j", "layer_cycle", { direction = "next" })
rex.bind("cmd+shift+k", "layer_cycle", { direction = "previous" })

local function is_run_rail(layer)
  if layer.kind ~= "floating" then return false end
  for _, block in ipairs(layer.blocks or {}) do
    local label = block.label or ""
    if label:sub(1, 5) == "run #" and label:sub(-5) == " rail" then return true end
  end
  return false
end

rex.action{
  name = "run_rail_focus",
  title = "Back to the Run Rail",
  description = "Focus the holotable run rail of the active window, from one of its shells.",
  category = "Panes",
  run = function(ctx)
    local session_id = ctx.session_id or rex.session_id
    local view, err = rex.session.view{ session_id = session_id }
    if view == nil then error(err, 0) end
    local window = active_window(view)
    if window == nil then error("no active window", 0) end
    for _, layer in ipairs(window.layers or {}) do
      if is_run_rail(layer) then
        local r, e = rex.session.set_layer_state{
          session_id = session_id,
          layer_id = layer.layer_id,
          state = "normal",
          focus = true,
        }
        if r == nil then error(e, 0) end
        return { layer_id = layer.layer_id }
      end
    end
    return { layer_id = nil }
  end,
}
rex.bind("ctrl+]", "run_rail_focus")

local RESIZE_STEP = 0.10
local RESIZE_MIN = 0.10
local RESIZE_MAX = 0.95

local function split_around(view, block_id)
  local function search(node)
    if node.split ~= nil then
      local sp = node.split
      local before, after = sp.before, sp.after
      local function holds(side)
        return side.block_id ~= nil and side.block_id == block_id
      end
      if holds(before) or holds(after) then
        return { direction = sp.direction, before = before, after = after }
      end
      local hit = search(sp.before)
      if hit == nil then hit = search(sp.after) end
      return hit
    end
    return nil
  end
  for _, layer in ipairs(view.windows and view.windows[1].layers or {}) do
    local hit = search(layer.layout)
    if hit ~= nil then return hit end
  end
  return nil
end

local function floating_layer_around(view, block_id)
  local window = active_window(view)
  if window == nil then return nil end
  for _, layer in ipairs(window.layers or {}) do
    if layer.kind == "floating" then
      for _, block in ipairs(layer.blocks or {}) do
        if block.block_id == block_id then return layer end
      end
    end
  end
  return nil
end

local function clamp(v, lo, hi) return math.max(lo, math.min(hi, v)) end

rex.action{
  name = "block_resize",
  title = "Resize the Focused Block",
  description = "Grow or shrink the focused block by 10 percent.",
  category = "Layouts",
  args = { direction = "string" },
  repeats = true,
  run = function(ctx, args)
    local grow = args.direction == "grow"
    local session_id = ctx.session_id or rex.session_id
    local view, err = rex.session.view{ session_id = session_id }
    if view == nil then error(err, 0) end
    local block_id = ctx.block_id or view.windows and view.windows[1].focused_block_id
    if block_id == nil then error("no focused block", 0) end

    local layer = floating_layer_around(view, block_id)
    if layer ~= nil then
      local x, y, w, h = unpack(layer.bounds)
      local scale = grow and (1 + RESIZE_STEP) or (1 - RESIZE_STEP)
      w = clamp(w * scale, RESIZE_MIN, RESIZE_MAX)
      h = clamp(h * scale, RESIZE_MIN, RESIZE_MAX)
      local cx, cy = x + w / 2, y + h / 2
      x = clamp(cx - w / 2, 0, 1 - w)
      y = clamp(cy - h / 2, 0, 1 - h)
      local r, e = rex.call("session.resize_layer", {
        session_id = session_id,
        layer_id = layer.layer_id,
        bounds = { x, y, w, h },
      })
      if r == nil then error(e, 0) end
      return { mode = "layer", w = w, h = h }
    end

    local hit = split_around(view, block_id)
    if hit == nil then
      return { mode = "none" }
    end
    local direction, before, after = hit.direction, hit.before, hit.after
    local sp = nil
    local function find_split(node)
      if node.split ~= nil then
        local s = node.split
        if (s.before.block_id ~= nil and s.before.block_id == block_id) or
           (s.after.block_id ~= nil and s.after.block_id == block_id) then
          return s
        end
        local f = find_split(s.before)
        if f == nil then f = find_split(s.after) end
        return f
      end
      return nil
    end
    for _, ly in ipairs(view.windows and view.windows[1].layers or {}) do
      sp = find_split(ly.layout)
      if sp ~= nil then break end
    end
    if sp == nil then return { mode = "none" } end

    local focused_is_before = sp.before.block_id == block_id
    local share = focused_is_before and sp.ratio or (1 - sp.ratio)
    share = share + (grow and RESIZE_STEP or -RESIZE_STEP)
    share = clamp(share, RESIZE_MIN, 1 - RESIZE_MIN)
    local ratio = focused_is_before and share or (1 - share)
    local r, e = rex.call("session.resize_pane", {
      session_id = session_id,
      direction = direction,
      before_block_id = before.block_id,
      after_block_id = after.block_id,
      ratio = ratio,
    })
    if r == nil then error(e, 0) end
    return { mode = "pane", ratio = ratio }
  end,
}
rex.bind("cmd+shift+=", "block_resize", { direction = "grow" })
rex.bind("cmd+shift+-", "block_resize", { direction = "shrink" })

local FLOATS = { "lazygit", "gh_dash", "tuicr_float" }

local FOCUS_STEPS = 10

local float_last = {}

local function float_in_view(window)
  local top
  for _, layer in ipairs(window.layers or {}) do
    if layer.kind == "floating" and layer.state ~= "minimized" then
      for _, block in ipairs(layer.blocks or {}) do
        if block.block_id == window.focused_block_id then return layer end
      end
      top = layer
    end
  end
  return top
end

local function holds_block(layer, block_id)
  if block_id == nil then return false end
  for _, block in ipairs(layer.blocks or {}) do
    if block.block_id == block_id then return true end
  end
  return false
end

local function block_in(window, block_id)
  for _, layer in ipairs(window.layers or {}) do
    if holds_block(layer, block_id) then return true end
  end
  return false
end

local function float_layer(view, layer_id)
  if layer_id == nil then return nil end
  for _, win in ipairs(view.windows or {}) do
    for _, layer in ipairs(win.layers or {}) do
      if layer.layer_id == layer_id then return layer end
    end
  end
  return nil
end

local function focus_back(session_id, window, layer)
  local focused = window.focused_block_id
  if focused ~= nil and not holds_block(layer, focused) then return focused end

  local cursor
  for _ = 1, FOCUS_STEPS do
    local ok, back = pcall(rex.call, "focus_history.reverse", {
      session_id = session_id,
      window_id = window.window_id,
      cursor = cursor,
    })
    if not ok or type(back) ~= "table" or back.block_id == nil then return nil end
    if not holds_block(layer, back.block_id) then
      if block_in(window, back.block_id) then return back.block_id end
      return nil
    end
    if back.reversed ~= true then return nil end
    cursor = back.cursor
  end
  return nil
end

rex.action{
  name = "layer_minimize",
  title = "Minimize or Restore a Floating Layer",
  description = "Hide the floating layer in view, or bring back the one used last.",
  category = "Panes",
  run = function(ctx, args)
    local session_id = ctx.session_id or rex.session_id
    local view, err = rex.session.view{ session_id = session_id }
    if view == nil then error(err, 0) end
    local window = active_window(view)
    if window == nil then error("no active window", 0) end

    local shown = float_in_view(window)
    if shown ~= nil then
      local back = focus_back(session_id, window, shown)
      local r, e = rex.session.set_layer_state{
        session_id = session_id,
        layer_id = shown.layer_id,
        state = "minimized",
      }
      if r == nil then error(e, 0) end
      float_last[session_id] = shown.layer_id
      if back == nil then
        return { layer_id = shown.layer_id, state = "minimized" }
      end
      local f, fe = rex.session.focus_block{ session_id = session_id, block_id = back }
      if f == nil then error(fe, 0) end
      return { layer_id = shown.layer_id, state = "minimized", focus = back }
    end

    local last = float_layer(view, float_last[session_id])
    if last ~= nil then
      local r, e = rex.session.set_layer_state{
        session_id = session_id,
        layer_id = last.layer_id,
        state = "normal",
        focus = true,
      }
      if r == nil then error(e, 0) end
      return { layer_id = last.layer_id, state = "normal" }
    end

    for _, name in ipairs(FLOATS) do
      local ok, opened = pcall(rex.invoke, name)
      if ok and type(opened) == "table" and opened.layer_id ~= nil then
        float_last[session_id] = opened.layer_id
        return { opened = name, layer_id = opened.layer_id, state = opened.state }
      end
    end
    return { count = 0 }
  end,
}
rex.bind("ctrl+a>m", "layer_minimize")

rex.action{
  name = "layer_minimize_all",
  title = "Minimize All Floating Layers",
  description = "Minimize every floating layer in the active window.",
  category = "Panes",
  run = function(ctx, args)
    local session_id = ctx.session_id or rex.session_id
    local view, err = rex.session.view{ session_id = session_id }
    if view == nil then error(err, 0) end
    local window = active_window(view)
    if window == nil then error("no active window", 0) end
    local minimized = 0
    local failed = 0
    for _, layer in ipairs(window.layers or {}) do
      if layer.kind == "floating" and layer.state ~= "minimized" then
        local r, e = rex.session.set_layer_state{
          session_id = session_id,
          layer_id = layer.layer_id,
          state = "minimized",
        }
        if r == nil then failed = failed + 1 else minimized = minimized + 1 end
      end
    end
    return { minimized = minimized, failed = failed }
  end,
}
rex.bind("ctrl+a>shift+m", "layer_minimize_all")

rex.bind("ctrl+a>f", "pane.float")

rex.bind("ctrl+a>ctrl+a", "pane.send_key", { key = "ctrl+a" })

rex.bind("ctrl+a>b", "client.sidebar.toggle")

rex.action{
  name  = "activity_search",
  title = "Activity Search",
  run = function()
    rex.client.queue("client.sidebar.activity.toggle")
    rex.client.queue("client.sidebar.filter.focus")
  end,
}
rex.bind("ctrl+a>o", "activity_search")
rex.bind("cmd+o", "activity_search")

rex.bind("ctrl+a>s", "session.switch")
rex.bind("cmd+s", "session.switch")

rex.bind("ctrl+a>shift+left", "pane.resize", { direction = "left" })
rex.bind("ctrl+a>shift+right", "pane.resize", { direction = "right" })
rex.bind("ctrl+a>shift+up", "pane.resize", { direction = "up" })
rex.bind("ctrl+a>shift+down", "pane.resize", { direction = "down" })

rex.bind("ctrl+a>;", "pane.focus_previous")

rex.bind("ctrl+a>shift+1", "pane.move_to_new_tab")

rex.bind("ctrl+a>,", "client.tab.rename")
rex.bind("ctrl+a>shift+7", "client.tab.close")

rex.bind("ctrl+a>shift+4", "session.rename")

for tab = 1, 9 do
  rex.bind("ctrl+a>" .. tab, "client.tab.goto", { index = tab })
end

dofile(os.getenv("HOME") .. "/.config/rex/plugins/leaf/init.lua").setup()

local one = { "drop", values = 1 }
local resumable = {
  codex = {
    run = { "codex", "resume", "--last" },
    commands = { bare = { "codex" }, resumed = { "codex", "resume" } },
    flags = {
      ["--last"] = "drop",
      ["-m"] = one, ["--model"] = one,
      ["-s"] = one, ["--sandbox"] = one,
      ["-a"] = one, ["--ask-for-approval"] = one,
      ["-p"] = one, ["--profile"] = one,
      ["-c"] = one, ["--config"] = one,
      ["--enable"] = one, ["--disable"] = one,
      ["--add-dir"] = one,
      ["--dangerously-bypass-approvals-and-sandbox"] = "drop",
      ["--approve-for-me"] = "drop",
      ["--search"] = "drop",
      ["--no-alt-screen"] = "drop",
    },
  },
  agy = {
    run = { "agy", "--continue" },
    commands = { bare = { "agy" } },
    flags = {
      ["-c"] = "drop", ["--continue"] = "drop",
      ["-i"] = one, ["--prompt-interactive"] = one,
      ["--conversation"] = one,
      ["--model"] = one, ["--mode"] = one, ["--effort"] = one,
      ["--agent"] = one, ["--project"] = one, ["--add-dir"] = one,
      ["--dangerously-skip-permissions"] = "drop",
      ["--sandbox"] = "drop",
      ["-p"] = "refuse", ["--print"] = "refuse", ["--prompt"] = "refuse",
    },
  },
}

for name, r in pairs(resumable) do
  for kind, command in pairs(r.commands) do
    rex.set("resume.trust." .. name .. "-" .. kind, {
      command = command,
      flags = r.flags,
      detect = true,
      run = r.run,
    })
  end
end
