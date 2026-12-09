local terminal = "com.superlogical.terminal.shell"

local CARD_W, CARD_H = 64, 11

local REVIEW_W, REVIEW_H = 78, 16

local SLACK_W, SLACK_H = 2, 1

local FALLBACK = { 0.24, 0.28, 0.52, 0.34 }

local ASSUMED = { cols = 190, rows = 60 }
local PLAUSIBLE = { min_cols = 90, max_cols = 400, min_rows = 18, max_rows = 120 }

local function plausible(cols, rows)
  return cols >= PLAUSIBLE.min_cols and cols <= PLAUSIBLE.max_cols
    and rows >= PLAUSIBLE.min_rows and rows <= PLAUSIBLE.max_rows
end

local function walk(node, visit)
  if node == nil then return end
  if node.split then
    walk(node.split.before, visit)
    walk(node.split.after, visit)
    return
  end
  visit(node)
end

local function median(values)
  if #values == 0 then return nil end
  table.sort(values)
  return values[math.floor((#values + 1) / 2)]
end

local function implied_window(session_id, node)
  if node.rect[3] <= 0 or node.rect[4] <= 0 then return nil end
  local size = rex.call("block.method", {
    session_id = session_id,
    block_id = node.block_id,
    method = "size",
  })
  if size == nil or size.columns <= 0 or size.rows <= 0 then return nil end
  local cols, rows = size.columns / node.rect[3], size.rows / node.rect[4]
  if not plausible(cols, rows) then return nil end
  return cols, rows
end

local function widest_window(session_id, windows)
  local best
  for _, win in ipairs(windows) do
    for _, layer in ipairs(win.layers or {}) do
      if layer.kind == "tiled" then
        walk(layer.layout, function(node)
          local cols, rows = implied_window(session_id, node)
          if cols ~= nil and (best == nil or cols > best[1]) then
            best = { cols, rows }
          end
        end)
      end
    end
  end
  return best
end

local function window_cells(session_id)
  local view, err = rex.call("session.view", { session_id = session_id })
  if view == nil then return nil, err end
  local widest = widest_window(session_id, view.windows or {})
  if widest == nil then return ASSUMED.cols, ASSUMED.rows end
  return math.floor(widest[1] + 0.5), math.floor(widest[2] + 0.5)
end

local function share(cells, total)
  return math.min(1, cells / total)
end

local function centered(w, h)
  return { (1 - w) / 2, (1 - h) / 2, w, h }
end

local function bounds_for(session_id, want_w, want_h)
  local cols, rows = window_cells(session_id)
  if cols < want_w or rows < want_h then return FALLBACK end
  return centered(share(want_w + SLACK_W, cols), share(want_h + SLACK_H, rows))
end

local function open_layer(ctx, want_w, want_h, command)
  local session_id = ctx.session_id or rex.session_id
  local layer, err = rex.session.new_layer{
    session_id = session_id,
    bounds = bounds_for(session_id, want_w, want_h),
    focus = true,
    layout = rex.layout.block{
      flavor = terminal,
      options = { command = command, size = { columns = want_w, rows = want_h } },
    },
  }
  if layer == nil then error(err, 0) end
  return { layer_id = layer.layer_id }
end

rex.action{
  name = "capture_note",
  title = "Capture Note",
  description = "Open the quicknote capture box in a floating layer.",
  category = "Notes",
  run = function(ctx, args)
    return open_layer(ctx, CARD_W, CARD_H, { "quicknote", "ui" })
  end,
}

rex.action{
  name = "process_notes",
  title = "Process Notes",
  description = "Walk the fleeting queue and promote captures into atomic notes.",
  category = "Notes",
  run = function(ctx, args)
    return open_layer(ctx, REVIEW_W, REVIEW_H, { "quicknote", "review" })
  end,
}

rex.bind("cmd+shift+n", "capture_note")
rex.bind("cmd+shift+e", "process_notes")

return {
  CARD_W = CARD_W,
  CARD_H = CARD_H,
  window_cells = window_cells,
  bounds_for = bounds_for,
}
