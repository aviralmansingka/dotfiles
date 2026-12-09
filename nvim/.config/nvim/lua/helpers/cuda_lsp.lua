local M = {}

local notified = {}

function M.on_macos_apple_silicon()
  local uname = vim.uv.os_uname()
  return uname.sysname == "Darwin" and uname.machine == "arm64"
end

function M.toolkit_present()
  if vim.fn.executable("nvcc") == 1 then
    return true
  end
  local cuda_path = os.getenv("CUDA_PATH") or os.getenv("CUDA_HOME")
  if cuda_path and vim.fn.filereadable(cuda_path .. "/include/cuda.h") == 1 then
    return true
  end
  for _, root in ipairs({ "/usr/local/cuda", "/opt/cuda", "/Developer/NVIDIA" }) do
    if vim.fn.filereadable(root .. "/include/cuda.h") == 1 then
      return true
    end
  end
  return false
end

function M.host_supports_full_cuda()
  if vim.uv.os_uname().sysname == "Linux" then
    return M.toolkit_present()
  end
  return false
end

function M.notify_if_unsupported(bufnr)
  bufnr = bufnr or 0
  if M.host_supports_full_cuda() then
    return
  end
  if M.on_macos_apple_silicon() and not notified.mac then
    notified.mac = true
    vim.schedule(function()
      vim.notify(
        "CUDA toolkit not found on macOS Apple Silicon (NVIDIA ships none). "
          .. "clangd will flag CUDA API symbols (cudaMalloc, __nv_bfloat16, cublas*); "
          .. "document symbols and local-symbol go-to-def/hover still work. "
          .. "For full CUDA LSP, open these files on the homelab/Linux CUDA toolkit.",
        vim.log.levels.WARN
      )
    end)
  end
end

function M._reset_notify_guard()
  notified = {}
end

return M
