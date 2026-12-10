local terminal = "com.superlogical.terminal.shell"

local function mission(args)
  local r, err = rex.exec(args)
  if r == nil then error(err, 0) end
  local envelope = rex.json.decode(r.stdout)
  if envelope == nil then error(r.stderr ~= "" and r.stderr or r.stdout, 0) end
  if envelope.ok ~= true then error(envelope.error and envelope.error.message or "mission command failed", 0) end
  return envelope.data
end

rex.action{
  name = "mission_sitrep",
  title = "Situation Report",
  description = "Open Holotable in a window of its own.",
  category = "Missions",
  run = function()
    local w, err = rex.session.new_window{
      window_label = "Situation Report",
      layout = rex.layout.block{
        flavor = terminal,
        options = { command = { "mission", "holotable" } },
      },
    }
    if w == nil then error(err, 0) end
    return { window_id = w.window_id }
  end,
}

rex.action{
  name = "mission_focus",
  title = "Focus the Captain",
  description = "Focus the captain window of one mission.",
  category = "Missions",
  args = { handle = "string" },
  run = function(ctx, args)
    local record = mission({ "mission", "steps", args.handle, "--record", "--json" })
    local sortie = (record.state.sorties or {})[record.state.sortie]
    local seat = sortie and sortie.seat
    if seat == nil or seat.mux ~= "rex" then error("No recorded Rex captain seat", 0) end
    local r, err = rex.call("session.focus_block", { session_id = seat.session, block_id = seat.block })
    if r == nil then error(err, 0) end
    return { handle = args.handle, block_id = seat.block }
  end,
}

rex.action{
  name = "mission_standdown",
  title = "Stand Down",
  description = "Stop a mission and preserve its sessions and claims.",
  category = "Missions",
  args = { handle = "string" },
  run = function(ctx, args)
    local record = mission({ "mission", "stop", args.handle, "--json" })
    return { handle = args.handle, status = record.state.status }
  end,
}

local picker = [[
line=$(mission list --json | jq -r '.data[] | select(.state.status == "ready") | [.handle, .mission.title] | @tsv' |
  fzf --header 'START MISSION' --delimiter '\t' --with-nth 2 --preview 'mission steps {1}' --preview-window 'down,60%') || exit 0
[ -n "$line" ] || exit 0
exec mission start "$(printf '%s' "$line" | cut -f1)"
]]

rex.action{
  name = "mission_start_pick",
  title = "Start a Mission",
  description = "Pick a ready mission and start its captain in this Rex session.",
  category = "Missions",
  run = function()
    local layer, err = rex.session.new_layer{
      bounds = { 0.12, 0.12, 0.76, 0.66 },
      focus = true,
      layout = rex.layout.block{
        flavor = terminal,
        options = { command = { "sh", "-lc", picker } },
      },
    }
    if layer == nil then error(err, 0) end
    return { layer_id = layer.layer_id }
  end,
}
