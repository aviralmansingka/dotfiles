return {
  {
    "sainnhe/gruvbox-material",
    enabled = true,
    priority = 1000,
    config = function()
      vim.g.gruvbox_material_transparent_background = 0

      vim.o.background = "dark"
      vim.g.gruvbox_material_foreground = "mix"
      vim.g.gruvbox_material_background = "medium"
      vim.g.gruvbox_material_ui_contrast = "low"
      vim.g.gruvbox_material_float_style = "blend"
      vim.g.gruvbox_material_statusline_style = "afterglow"
      vim.g.gruvbox_material_cursor = "auto"
      vim.g.gruvbox_material_enable_italic = 1
      vim.g.gruvbox_material_enable_bold = 1
      vim.g.gruvbox_material_diagnostic_line_highlight = 1
      vim.g.gruvbox_material_dim_inactive_windows = 0

      vim.cmd.colorscheme("gruvbox-material")

      vim.api.nvim_create_autocmd("ColorScheme", {
        callback = function()
          vim.api.nvim_set_hl(0, "FloatTitle", { bg = "#282828", fg = "#f28534" })
          vim.api.nvim_set_hl(0, "NormalFloat", { bg = "#282828" })
          vim.api.nvim_set_hl(0, "FloatBorder", { bg = "#282828", fg = "#504945" })
          vim.api.nvim_set_hl(0, "VertSplit", { bg = "#282828", fg = "#504945" })
          vim.api.nvim_set_hl(0, "TerminalNormal", { bg = "#282828", fg = "#ebdbb2" })
          vim.api.nvim_set_hl(0, "NeotestTest", { bg = "NONE" })
          vim.api.nvim_set_hl(0, "NeotestUnknown", { bg = "NONE" })
        end,
      })

      vim.cmd("doautocmd ColorScheme")

      local gruvbox_bg = "#282828"
      local normal_fg = "#ebdbb2"

      local snacks_groups = {
        "SnacksPicker",
        "SnacksPickerTitle",
        "SnacksPickerFooter",
        "SnacksPickerPrompt",
        "SnacksPickerTotals",
        "SnacksPickerInputCursorLine",
        "SnacksPickerListCursorLine",
        "SnacksPickerMatch",
        "SnacksPickerDir",
        "SnacksPickerBufFlags",
        "SnacksPickerKeymapRhs",
        "SnacksPickerToggle",
        "SnacksPickerInputBorder",
        "SnacksPickerInputSearch",
        "SnacksPickerListBorder",
        "SnacksPickerList",
        "SnacksPickerListTitle",
        "SnacksPickerPreviewBorder",
        "SnacksPickerPreview",
        "SnacksPickerPreviewTitle",
        "SnacksPickerBoxBorder",
      }

      for _, group in ipairs(snacks_groups) do
        vim.api.nvim_set_hl(0, group, { bg = gruvbox_bg, fg = normal_fg })
      end

      vim.api.nvim_set_hl(0, "SnacksPickerListCursorLine", { bg = "#45403d", fg = normal_fg })
      vim.api.nvim_set_hl(0, "SnacksPickerInputCursorLine", { bg = "#45403d", fg = normal_fg })

      vim.api.nvim_set_hl(0, "SnacksPickerBorder", { bg = gruvbox_bg, fg = "#504945" })

      vim.api.nvim_set_hl(0, "SnacksPickerWindow", { bg = gruvbox_bg })

      vim.api.nvim_set_hl(0, "markdownListMarker", { fg = "#80aa9e", bold = true })
      vim.api.nvim_set_hl(0, "markdownH1", { fg = "#f28534", bold = true })
      vim.api.nvim_set_hl(0, "markdownH2", { fg = "#e9b143", bold = true })
      vim.api.nvim_set_hl(0, "markdownH3", { fg = "#b0b846", bold = true })
      vim.api.nvim_set_hl(0, "markdownH4", { fg = "#80aa9e", bold = true })
      vim.api.nvim_set_hl(0, "markdownH5", { fg = "#d3869b", bold = true })
      vim.api.nvim_set_hl(0, "markdownH6", { fg = "#f2594b", bold = true })
      vim.api.nvim_set_hl(0, "RenderMarkdownH1", { fg = "#f28534", bold = true })
      vim.api.nvim_set_hl(0, "RenderMarkdownH2", { fg = "#e9b143", bold = true })
      vim.api.nvim_set_hl(0, "RenderMarkdownH3", { fg = "#b0b846", bold = true })
      vim.api.nvim_set_hl(0, "RenderMarkdownH4", { fg = "#80aa9e", bold = true })
      vim.api.nvim_set_hl(0, "RenderMarkdownH5", { fg = "#d3869b", bold = true })
      vim.api.nvim_set_hl(0, "RenderMarkdownH6", { fg = "#f2594b", bold = true })

      vim.api.nvim_set_hl(0, "RenderMarkdownH1Bg", { bg = "#64432b" })
      vim.api.nvim_set_hl(0, "RenderMarkdownH2Bg", { bg = "#615130" })
      vim.api.nvim_set_hl(0, "RenderMarkdownH3Bg", { bg = "#505331" })
      vim.api.nvim_set_hl(0, "RenderMarkdownH4Bg", { bg = "#424f4b" })
      vim.api.nvim_set_hl(0, "RenderMarkdownH5Bg", { bg = "#5b444a" })
      vim.api.nvim_set_hl(0, "RenderMarkdownH6Bg", { bg = "#643632" })

      vim.api.nvim_set_hl(0, "RenderMarkdownChecked", { fg = "#b8bb26" })
      vim.api.nvim_set_hl(0, "RenderMarkdownUnchecked", { fg = "#504945" })
      vim.api.nvim_set_hl(0, "RenderMarkdownTodo", { fg = "#fabd2f" })

      vim.api.nvim_set_hl(0, "BlinkGhostText", { fg = "#665c54", bg = "#282828" })

      vim.api.nvim_set_hl(0, "BlinkCmpMenu", { bg = "#282828", fg = "#ebdbb2" })
      vim.api.nvim_set_hl(0, "BlinkCmpMenuBorder", { bg = "#282828", fg = "#ebdbb2" })
      vim.api.nvim_set_hl(0, "BlinkCmpDoc", { bg = "#282828", fg = "#ebdbb2" })
      vim.api.nvim_set_hl(0, "BlinkCmpDocBorder", { bg = "#282828", fg = "#ebdbb2" })
      vim.api.nvim_set_hl(0, "BlinkCmpSource", { bg = "#282828", fg = "#928374" })
      vim.fn.sign_define(
        "DapBreakpoint",
        { text = "●", texthl = "DapBreakpoint", linehl = "DapBreakpointLine", numhl = "DapBreakpointNum" }
      )
      vim.fn.sign_define(
        "DapBreakpointCondition",
        { text = "◐", texthl = "DapBreakpointCondition", linehl = "DapBreakpointLine", numhl = "DapBreakpointNum" }
      )
      vim.fn.sign_define("DapLogPoint", { text = "◆", texthl = "DapLogPoint", linehl = "", numhl = "" })
      vim.fn.sign_define(
        "DapStopped",
        { text = "→", texthl = "DapStopped", linehl = "DapStoppedLine", numhl = "DapStoppedNum" }
      )
      vim.fn.sign_define(
        "DapBreakpointRejected",
        { text = "○", texthl = "DapBreakpointRejected", linehl = "", numhl = "" }
      )
      vim.fn.sign_define(
        "DapException",
        { text = "❌", texthl = "DapException", linehl = "DapExceptionLine", numhl = "DapExceptionNum" }
      )

      vim.api.nvim_set_hl(0, "DapBreakpoint", { fg = "#d8a657" })
      vim.api.nvim_set_hl(0, "DapBreakpointLine", { bg = "#3c3110" })
      vim.api.nvim_set_hl(0, "DapBreakpointNum", { fg = "#d8a657" })
      vim.api.nvim_set_hl(0, "DapBreakpointCondition", { fg = "#fabd2f" })
      vim.api.nvim_set_hl(0, "DapStopped", { fg = "#7daea3" })
      vim.api.nvim_set_hl(0, "DapStoppedLine", { bg = "#1f2c2e" })
      vim.api.nvim_set_hl(0, "DapStoppedNum", { fg = "#7daea3", bold = true })
      vim.api.nvim_set_hl(0, "DapLogPoint", { fg = "#89b482" })
      vim.api.nvim_set_hl(0, "DapBreakpointRejected", { fg = "#928374" })
      vim.api.nvim_set_hl(0, "DapException", { fg = "#ea6962" })
      vim.api.nvim_set_hl(0, "DapExceptionLine", { bg = "#3d1f1f" })
      vim.api.nvim_set_hl(0, "DapExceptionNum", { fg = "#ea6962", bold = true })
    end,
  },
}
