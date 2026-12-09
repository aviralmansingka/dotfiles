return {
  { import = "lazyvim.plugins.extras.lang.java" },

  {
    "rcasia/neotest-java",
    ft = "java",
    config = function()
      local Path = require("neotest-java.model.path")

      if rawget(Path, "_dotfiles_path_coerce_patch") then
        return
      end
      Path._dotfiles_path_coerce_patch = true

      local original_new = Path.new
      Path.new = function(raw_path, opts)
        if type(raw_path) == "table" and type(raw_path.to_string) == "function" then
          raw_path = raw_path:to_string()
        end
        return original_new(raw_path, opts)
      end

      local sentinel = original_new("/", { separator = function() return "/" end })
      local mt = getmetatable(sentinel)
      if mt and type(mt.__index) == "table" and type(mt.__index.append) == "function" then
        local original_append = mt.__index.append
        mt.__index.append = function(self, other)
          if type(other) == "table" and type(other.to_string) == "function" then
            other = other:to_string()
          end
          return original_append(self, other)
        end
      end
    end,
  },

  {
    "nvim-neotest/neotest",
    optional = true,
    opts = {
      adapters = {
        ["neotest-java"] = {},
      },
    },
  },
}
