local here = debug.getinfo(1, "S").source
here = here:sub(1, 1) == "@" and here:sub(2) or here
local H = dofile(vim.fs.dirname(here) .. "/harness.lua")
H.setup()

H.run("link_picker_spec", function()
  local dir = vim.fn.tempname()
  vim.fn.mkdir(dir, "p")
  vim.env.LINK_PICKER_GOOGLE_CREDENTIALS = dir

  local commands, picked = {}, nil
  local original_system, original_executable = vim.system, vim.fn.executable
  local answers = {
    ["google-workspace-exec"] = { token = "from-openbao", expiry = "2026-01-01T00:00:00" },
    curl_token = { access_token = "from-file", expires_in = 3600 },
    curl_files = { files = { { id = "1", name = "Plan", webViewLink = "https://example.com/1" } } },
  }
  vim.system = function(cmd, _, cb)
    commands[#commands + 1] = table.concat(cmd, " ")
    local key = cmd[1]
    if key == "curl" then
      key = commands[#commands]:find("drive/v3/files", 1, true) and "curl_files" or "curl_token"
    end
    cb({ code = 0, stdout = vim.json.encode(answers[key]), stderr = "" })
  end
  vim.fn.executable = function(name)
    return name == "google-workspace-exec" and 1 or original_executable(name)
  end
  _G.Snacks = { picker = { pick = function(opts) picked = opts.items end } }

  local function pick()
    package.loaded["helpers.link_picker"] = nil
    commands, picked = {}, nil
    require("helpers.link_picker").pick("drive")
    vim.wait(1000, function() return picked ~= nil end)
  end

  pick()
  H.eq(picked[1].title, "Plan", "Drive files are listed without a credentials file")
  H.eq(commands[1]:find("google-workspace-exec --", 1, true), 1, "the token comes from the wrapper")
  H.eq(commands[2]:find("Bearer from-openbao", 1, true) ~= nil, true, "Drive gets the wrapper's token")

  vim.fn.writefile({ vim.json.encode({ refresh_token = "r", client_id = "c", client_secret = "s" }) }, dir .. "/a.json")
  pick()
  H.eq(picked[1].title, "Plan", "Drive files are listed from a credentials file")
  H.eq(commands[2]:find("Bearer from-file", 1, true) ~= nil, true, "a credentials file still wins")

  vim.system, vim.fn.executable = original_system, original_executable
end)
