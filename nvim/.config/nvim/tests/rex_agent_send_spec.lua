local here = debug.getinfo(1, "S").source
here = here:sub(1, 1) == "@" and here:sub(2) or here
local H = dofile(vim.fs.dirname(here) .. "/ci/harness.lua")
local config_root = H.setup()

vim.opt.runtimepath:prepend(config_root)
package.path = config_root .. "/lua/?.lua;" .. config_root .. "/lua/?/init.lua;" .. package.path

local mux = require("plugins.agent.mux")
local rex = require("plugins.agent.rex")
local send = require("plugins.agent.send")

local function assert_eq(actual, expected, msg)
  if actual ~= expected then
    error(string.format("%s\nexpected: %s\nactual:   %s", msg, vim.inspect(expected), vim.inspect(actual)), 2)
  end
end

local function assert_table(actual, expected, msg)
  if vim.inspect(actual) ~= vim.inspect(expected) then
    error(string.format("%s\nexpected: %s\nactual:   %s", msg, vim.inspect(expected), vim.inspect(actual)), 2)
  end
end

H.run("rex_agent_send_spec", function()
  local actions = {}
  local restore_send = H.replace(send, "send", function()
    table.insert(actions, "send")
    return true
  end)
  local restore_prompt = H.replace(send, "prompt_selection", function()
    table.insert(actions, "prompt_selection")
  end)
  local mappings = {}
  for _, key in ipairs(require("plugins.sidekick").keys) do
    if key[1] == "<leader>at" then
      local modes = type(key.mode) == "table" and key.mode or { key.mode or "n" }
      for _, mode in ipairs(modes) do
        mappings[mode] = key[2]
      end
    end
  end
  assert(mappings.n, "missing normal <leader>at")()
  assert_table(actions, { "send" }, "normal <leader>at sends the buffer")
  assert(mappings.x, "missing visual <leader>at")()
  assert_table(actions, { "send", "prompt_selection" }, "visual <leader>at prompts for the selection")
  restore_send()
  restore_prompt()

  local restore_session = H.replace(vim.env, "REX_SESSION", "session:test")
  local restore_block = H.replace(vim.env, "REX_BLOCK", "block:self")
  local restore_server = H.replace(vim.env, "REX_SERVER", nil)
  local restore_term = H.replace(vim.env, "TERM_PROGRAM", nil)
  local saved_run = rex.run

  assert_eq(mux.kind(), "rex", "a Rex block with a session selects the Rex adapter")

  vim.env.REX_SESSION = ""
  vim.env.REX_SERVER = "socket:test"
  assert_eq(mux.kind(), "rex", "a Rex block beside REX_SERVER still selects Rex")

  vim.env.REX_SERVER = ""
  vim.env.TERM_PROGRAM = ""
  assert_eq(mux.kind(), nil, "a bare REX_BLOCK selects nothing")

  vim.env.REX_BLOCK = ""
  vim.env.TERM_PROGRAM = ""
  assert_eq(mux.kind(), nil, "no mux environment selects no adapter")

  vim.env.REX_SESSION = "session:test"
  vim.env.REX_BLOCK = "block:self"
  local calls
  local function stub(blocks, agents)
    calls = {}
    rex.run = function(args)
      table.insert(calls, args)
      if args[1] == "block" and args[2] == "ls" then
        return { blocks = blocks }
      end
      if args[1] == "block" and args[2] == "call" then
        local block = args[6]
        return agents[block] and { foreground = { argv0 = "pi" } } or { foreground = { argv0 = "zsh" } }
      end
      return {}
    end
  end

  stub({
    { block_id = "block:self", window_id = "window:a" },
    { block_id = "block:pi-here", window_id = "window:a" },
    { block_id = "block:pi-other", window_id = "window:b" },
  }, { ["block:pi-here"] = true, ["block:pi-other"] = true })
  local target = rex.resolve()
  assert_eq(target and target.id, "block:pi-here", "a pi block in this window wins")
  assert_eq(target and target.mux, "rex", "the target names its adapter")

  stub({
    { block_id = "block:self", window_id = "window:a" },
    { block_id = "block:shell", window_id = "window:a" },
    { block_id = "block:pi-other", window_id = "window:b" },
  }, { ["block:pi-other"] = true })
  assert_eq(rex.resolve(), nil, "a pi block in another window is not a fallback")

  stub({
    { block_id = "block:self", window_id = "window:a" },
    { block_id = "block:pi-one", window_id = "window:a" },
    { block_id = "block:pi-two", window_id = "window:a" },
  }, { ["block:pi-one"] = true, ["block:pi-two"] = true })
  assert_eq(rex.resolve(), nil, "two pi blocks in this window are ambiguous")

  stub({ { block_id = "block:self", window_id = "window:a" } }, {})
  local none, err = rex.resolve()
  assert_eq(none, nil, "no pi block resolves no target")
  assert(err:match("No pi block") ~= nil, "the error names the missing agent")

  vim.env.REX_BLOCK = ""
  local outside, outside_err = rex.resolve()
  assert_eq(outside, nil, "outside a Rex block there is no target")
  assert(outside_err:match("Not running inside a Rex block") ~= nil, "the error names the missing block")
  vim.env.REX_BLOCK = "block:self"

  calls = {}
  rex.run = function(args)
    table.insert(calls, args)
    return {}
  end
  assert_eq(rex.deliver({ id = "block:pi" }, "hello"), true, "deliver reports success")
  assert_table(calls[1], { "send", "-s", "session:test", "-b", "block:pi", "--", rex.paste("hello") },
    "text reaches the block as one bracketed paste")
  assert_table(calls[2], { "send-key", "-s", "session:test", "-b", "block:pi", "enter" },
    "Enter submits the prompt")

  calls = {}
  rex.run = function(args)
    table.insert(calls, args)
    if args[1] == "send" then
      return nil, "boom"
    end
    return {}
  end
  assert_eq(rex.deliver({ id = "block:pi" }, "hello"), false, "a failed send reports failure")
  assert_eq(#calls, 1, "a failed send never presses Enter")

  assert_eq(rex.paste("a\nb"), "\27[200~a\nb\27[201~", "multi-line text is one bracketed paste")
  assert_eq(rex.paste("x\27[201~y"), "\27[200~xy\27[201~", "a forged closing marker is stripped")

  vim.env.REX_SESSION = nil
  vim.env.REX_SERVER = nil
  vim.env.TERM_PROGRAM = "rex"
  assert_eq(mux.kind(), "rex", "TERM_PROGRAM and REX_BLOCK select Rex without a session")
  stub({
    { block_id = "block:self", window_id = "window:a" },
    { block_id = "block:pi", window_id = "window:a" },
  }, { ["block:pi"] = true })
  assert_eq(send.send({ payload = "from the spec", label = "spec" }), true,
    "send delivers through Rex without REX_SESSION")
  assert_table(calls, {
    { "block", "ls", "-s", "block:self", "--json" },
    { "block", "call", "-s", "block:self", "-b", "block:pi", "process" },
    { "send", "-s", "block:self", "-b", "block:pi", "--", rex.paste("from the spec") },
    { "send-key", "-s", "block:self", "-b", "block:pi", "enter" },
  }, "resolution and delivery use the current block as the session selector")

  local fallback_payload
  rex.run = function()
    return { blocks = { { block_id = "block:self", window_id = "window:a" } } }
  end
  local fell_back = send.send({
    payload = "x",
    label = "spec",
    fallback = function(payload)
      fallback_payload = payload
      return true
    end,
  })
  assert_eq(fell_back, true, "no agent beside this pane delegates to the fallback")
  assert_eq(fallback_payload, "x", "the fallback receives the payload")

  rex.run = saved_run
  restore_session()
  restore_block()
  restore_server()
  restore_term()
end)
