local here = debug.getinfo(1, "S").source
here = here:sub(1, 1) == "@" and here:sub(2) or here
local H = dofile(vim.fs.dirname(here) .. "/ci/harness.lua")
local config_root = H.setup()

local cli = require("plugins.sidekick.ask.cli")

local function assert_eq(actual, expected, msg)
  if not vim.deep_equal(actual, expected) then
    error(string.format("%s\nexpected: %s\nactual:   %s", msg, vim.inspect(expected), vim.inspect(actual)), 2)
  end
end

H.run("sidekick_ask_cli_spec", function()
  local real_system = vim.system
  local function spawn_with(process_result, prompt, opts)
    local invocation
    local callback_result
    local process = { marker = "system-object" }
    vim.system = function(cmd, opts, callback)
      invocation = { cmd = cmd, opts = opts }
      callback(process_result)
      return process
    end

    local returned = cli.spawn(prompt or "test", function(result)
      callback_result = result
    end, opts)
    assert_eq(returned, process, "spawn returns the process object so callers can cancel it")
    vim.cmd("sleep 10m")
    assert(callback_result ~= nil, "scheduled spawn callback ran during the sleep pump")
    vim.system = real_system
    return invocation, callback_result
  end

  local function command(provider, model, prompt)
    return { "pi", "--provider", provider, "--model", model, "--no-tools", "--no-session", "--print", "--", prompt }
  end

  local success = { code = 0, stdout = "The answer.\n\n", stderr = "pi startup banner\n" }
  local ask = { mode = "ask" }
  local invocation, result = spawn_with(success, "First question", ask)
  local second = spawn_with(success, "Second question", ask)
  local model = "deepseek/deepseek-v4.1-flash-ultrafast"
  assert_eq(invocation.cmd, command("opengateway", model, "First question"), "ask starts a fresh DeepSeek chat")
  assert_eq(second.cmd, command("opengateway", model, "Second question"), "the next ask sends only its own prompt")
  local edit = spawn_with(success, "Edit this")
  assert_eq(edit.cmd, command("fireworks", "accounts/fireworks/routers/glm-5p3-fast", "Edit this"), "edit keeps GLM")
  assert_eq(invocation.opts.cwd, vim.fn.getcwd(), "pi runs from the active Neovim working directory")
  assert_eq(invocation.opts.text, true, "pi output is captured as text")
  assert_eq(result.ok, true, "stdout produces a successful ask result")
  assert_eq(result.result, "The answer.", "only trimmed stdout becomes the answer")
  assert_eq(result.tokens, { input = 0, output = 0 }, "the existing result token shape is preserved")
  assert(type(result.duration_ms) == "number", "the existing result duration is preserved")

  local _, stderr_failure = spawn_with({ code = 7, stdout = "", stderr = "provider unavailable\n" })
  assert_eq(stderr_failure, { ok = false, err = "provider unavailable" }, "stderr explains a failed pi process")

  local _, exit_failure = spawn_with({ code = 9, stdout = "", stderr = "" })
  assert_eq(exit_failure, { ok = false, err = "pi exited with code 9" }, "exit status is used when stderr is empty")

  local _, empty_failure = spawn_with({ code = 0, stdout = "\n", stderr = "banner only\n" })
  assert_eq(empty_failure, { ok = false, err = "pi: empty result" }, "stderr banner noise is not mistaken for an answer")

  vim.system = real_system
end)
