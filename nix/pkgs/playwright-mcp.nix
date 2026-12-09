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
  text = builtins.readFile ../../scripts/playwright-mcp;

  meta = {
    description = "Playwright MCP server on CHROME_PATH, headless when there is no display";
    mainProgram = "playwright-mcp";
    license = lib.licenses.mit;
  };
}
