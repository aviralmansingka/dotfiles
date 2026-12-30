---
name: roam-editor
description: Use in Pi Roam for /nvim, /tuicr and /mermaid. Open Neovim with RPC, review changes in tuicr, or render Mermaid locally.
---

Read the corresponding shared skill in `~/.agents/skills/`. In Roam, replace only its
multiplexer or chat integration with the native tools below. Do not start Rex or tmux.

For interactive programs, use `pi__terminals__tools__open` in Code Mode with a short `name`,
absolute `cwd`, `command` and `wait: "quiet"`. Quote each resolved argument separately.
Reject line breaks. Never paste the request into a shell. Check the terminal output.
Keep the window number for this session. Report missing tools instead of installing them.

## Neovim

Read `nvim/SKILL.md` and `nvimr/SKILL.md`. For a new editor:

1. Run `mktemp -d /tmp/pi-nvim.XXXXXXXX` with bash. Use `<directory>/rpc` as the socket.
2. Apply the shared skill's checkout-local `XDG_CONFIG_HOME` rule to the editor command only.
   Open `nvim --listen '<socket>' -- '<absolute-path>'` in the terminal. Supply all requested
   files after `--`. Use `.` for the current folder.
3. Verify the socket with `nvim --server '<socket>' --remote-expr 'getcwd()'` from bash.
   Report the terminal number and socket. Keep this pair for later requests.

Reuse the verified editor for this folder unless the user requests another one.
Use `nvim --server '<socket>' --remote '<absolute-path>'` to open another file.
For a requested line, use `--remote-expr 'cursor(42,1)'` with the positive line number.
Use `--remote-expr 'bufname("%")'` to inspect the active file. Verify the target first.
If the socket fails or the folder differs, stop and identify the correct editor.
Do not rely on `nvimr` auto-discovery: a failed socket can select another editor.

## tuicr

Read `tuicr/SKILL.md`. Run `tuicr review list --repo '<checkout>'`. Match the checkout
and review target, not just the repository. A saved review does not prove a TUI is open.
Reuse the matching live window. Otherwise, for interactive review, open `tuicr -w` in the
checkout. Use `tuicr -r '<range>'` or `tuicr pr '<PR>'` for an explicit target instead.

List sessions again when the review is saved. Ask if more than one slug matches.
Read feedback with `tuicr review comments --repo '<checkout>' --session '<slug>'`.
Use the shared skill's `review add` rules for explicit agent comments. Do not export or
publish by default. Roam has no wrapper watch callback. Ask the user to signal when ready.

## Mermaid

Read `mermaid/SKILL.md` for layout and verification. Use local `mmdflux` instead of the
Pi CLI chat tool. Read a source file or supply Mermaid via stdin with a quoted here-document
and a unique delimiter. Do not send source to an external service.

Render with `mmdflux -f svg`. Check the exit status and complete SVG before display.
Use `pi__html_widgets__widget__make` in Code Mode with a descriptive `name` and `html`
containing a white background and an image with the SVG as a data URL:
`<img alt="Diagram" src="data:image/svg+xml,${encodeURIComponent(svg)}">`.
Use a JavaScript template literal with the renderer output as `svg`, not raw user HTML.
For text or if widgets are unavailable, run `mmdflux -f text --color off` and show the
result in a fenced text block. If rendering fails, report the error and provide the source.
