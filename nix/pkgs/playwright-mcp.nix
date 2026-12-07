# playwright-mcp: the Playwright MCP server, pointed at CHROME_PATH.
#
# The script lives in scripts/playwright-mcp (headless and browser logic,
# tested by scripts/test-playwright-mcp.sh); this package puts it on PATH with
# the node it runs npx from. It names no browser: CHROME_PATH comes from the
# platform layer (nix/modules/linux: nixpkgs chromium; nix/modules/macbook: the
# Google Chrome cask), so ../modules/core can carry it and stay browser-free.
{
  lib,
  writeShellApplication,
  nodejs,
  coreutils,
}:

writeShellApplication {
  name = "playwright-mcp";
  runtimeInputs = [
    nodejs
    coreutils
  ];
  # The tracked script as is: writeShellApplication writes its own shebang and
  # `set -euo pipefail`, so the script's shebang is a comment here and its `set`
  # line a no-op repeat.
  text = builtins.readFile ../../scripts/playwright-mcp;

  meta = {
    description = "Playwright MCP server on CHROME_PATH, headless when there is no display";
    mainProgram = "playwright-mcp";
    license = lib.licenses.mit;
  };
}
