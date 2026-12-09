# tb-vim: vim-style keyboard navigation for terminal-browser tabs.
{
  lib,
  writeShellApplication,
  nodejs,
}:

let
  src = ../../scripts/tb-vim;
in
writeShellApplication {
  name = "tb-vim";
  runtimeInputs = [ nodejs ];
  text = ''
    exec node ${src}/tb-vim.mjs "$@"
  '';

  meta = {
    description = "Vim-style keyboard navigation for terminal-browser tabs";
    mainProgram = "tb-vim";
    license = lib.licenses.mit;
  };
}
