# Holotable: run a message's shell commands in a Rex float

Status: draft for review. Nothing is built yet.

## The ask

On a selected message that holds shell commands, a key `e` opens a picker. Enter runs
the checked commands. `A` runs all of them with no further confirmation. The run opens
a floating window with a narrow command rail on the left and the live terminal of the
hovered command on the right. Each rail row shows a status: green when done, yellow
while running, red when failed. Focus starts in the rail, and `j`/`k` moves the hover.
With a single command there is no rail, only the terminal. The terminal is a real
shell: you see the command typed at the prompt and its output streaming. The floats are
Rex floats.

## 1. What Rex offers

`dl.superlogical.com` is blocked in the session this draft was written in. The pinned
tarball (`pkgs.superlogical.com/rex/nix/stable/1.0.1.tar.gz`) redirects there, so I
couldn't read Rex's own `--help` or source. This list comes from the places the repo
already calls Rex, and each item names its caller. Items marked **verify** need one
look at `rex --help` before we build on them.

| Need | Rex surface | Used today in |
|---|---|---|
| Floating window | `session.new_layer {session_id, window_id, bounds:{x,y,w,h} (fractions), focus, layout}` → `{layer_id, block_ids}` | `internal/app/seat/seat.go` `Float`, `rex/.config/rex/review.lua`, `notes.lua` |
| Hide or show a float | `session.set_layer_state {layer_id, state: minimized\|normal, focus}` | `seat.go`, `review.lua` |
| Find floats, blocks and sizes | `session.view` (windows → layers (`kind: floating\|tiled`, `state`) → blocks, layout tree with `split.before/after` and `rect`), `block.method size\|pwd\|process` | `seat.go`, `notes.lua`, `init.lua` |
| Splits inside a layout | `layout` nodes are `block{flavor,label,options}` or `split{before,after,…}`. CLI: `rex split -b B --split=right\|down --focus=false --json -- CMD` | `notes.lua` walks the split tree; `visualize`/`nvim` skills |
| Split ratio | `rex split` makes an even split. **Verify** the ratio field of a `split` node (the rail needs about 28 columns) | — |
| Real shell block | flavor `com.superlogical.terminal.shell`, `options:{command:[…], cwd, shell, size:{columns,rows}}` | `seat.go` `Window`/`Float` |
| Type into a shell | `rex send -s S -b B -- TEXT` and `rex send-key -s S -b B enter` | `pi/…/subagents/rex.ts`, `nvim/…/agent/rex.lua` |
| Read the screen | `rex capture -b B --trim --unwrap [--format ansi]` | `rex.ts`, `visualize` skill |
| Exit status | `rex block call B process` → `{foreground, ancestors, last_exit}`. **Verify** that `last_exit` is the last command run *in* the shell, not the shell's own exit | `rex.ts` `readProcessInfo` |
| Program state | `rex block call B program_status` → `records[{app,state}]` | `rex.ts` |
| Event stream | `rex events --json` (**verify**: does it carry block exit or command-finished events?) | `tasktrace/src/tasktrace/rex.py` |
| Focus | `session.focus_block {block_id}`, the `focus` flag on `new_layer` and `set_layer_state` | `runs/open.go`, `seat.go` |
| Close | `rex block close [-s S] B`, `rex window close` | `rex.ts`, `visualize` skill |
| Keys inside a float | Rex binds keys globally (`rex.bind("ctrl+a>…", action)`) and Lua actions (`rex.action{…}`). The program in the focused block gets every other key. Rex has no per-float keymap that I can see | `rex/.config/rex/init.lua` |

Two things Rex does not show anywhere in the repo:

- A status-coloured list widget. Rex draws blocks, and the program inside a block draws
  its rows, so the rail has to be a small program.
- A way to swap which block fills a split slot (tabs inside a pane). **Verify.** This is
  the question the design below depends on.

### Other options

- **A Bubble Tea program in a Rex float.** Holotable is built this way: Bubble Tea v2,
  Lip Gloss v2 and Bubbles keys. It can draw the rail with status glyphs and handle
  `j`/`k`/Enter/`A` exactly as the owner described.
- **Real ptys under that program.** `github.com/creack/pty` starts `$SHELL` in a pty,
  and `github.com/charmbracelet/x/vt` (the Charm VT emulator, a sibling of the `x/ansi`
  package already in `go.mod`) turns the pty's bytes into a screen that Bubble Tea can
  draw. The shell, the typed command and the output are all real. Everything is
  testable with a fake `$SHELL` on `PATH`. The cost: a screen emulated inside a screen.
  Scrollback, mouse selection, kitty images and copy mode would be ours to build,
  where Rex already has them.

## 2. Recommended split

**Rex owns the float and the terminals. Go owns the picker and the rail.**

```
holotable (Bubble Tea, in its own Rex block)
 ├─ cmdscan: message markdown → []Command{script, lang, placeholders, danger}
 ├─ picker overlay (a holotable modal, like the react and file pickers)
 └─ on Enter / A:
      write RunSpec → $XDG_STATE_HOME/mission/runs/<msg-id>-<n>.json
      rex api call session.new_layer {
        window_id: window holding $REX_BLOCK, focus: true,
        bounds: centered, about 80% × 75%,
        layout: split(right) {
          before: block "run rail"  → [mission, holotable, rail, <spec>]   ~28 cols
          after:  block "run 1/N"   → [$SHELL, -l, -i], cwd: spec.cwd
        } }

mission holotable rail <spec>   (new Bubble Tea program, in the left block)
 ├─ for each command, in order:
 │    open (or reuse) its Rex shell block
 │    rex send -b B -- "<script>"; rex send-key -b B enter   ← the real typed command
 │    poll rex block call B process until the foreground job returns
 │    status ← last_exit (0 ✓, else ✗ N)
 ├─ j/k: show the hovered command's block in the right slot
 └─ q: close blocks and layer (or minimize while anything runs)
```

How the right slot changes with the hover depends on what Rex can do. From best to
fallback:

1. **Rex swaps blocks in a slot.** One float. The rail asks Rex to show block N on the
   right. This is the cleanest, if the API exists.
2. **One float per command beside a rail float.** All of these Rex calls already work
   in this repo. The rail is one float layer. Each command has its own float layer,
   with bounds that sit flush to the rail's right. The rail restores the hovered
   command's layer and minimizes the rest with `set_layer_state`. It looks like one
   window, but dragging one layer breaks the illusion.
3. **A Go pty in one float.** The rail program also hosts the terminals:
   `creack/pty` plus `x/vt`. This is still a real shell with the command typed in, but
   it's a terminal we draw ourselves.

**Recommendation.** Spend half a day of the first PR on a spike against real Rex to see
whether (1) exists. Otherwise ship (2). Either way, the rail's model is a pure Bubble
Tea model behind a `Terminals` port:

```go
type Terminals interface {
    Open(cwd string) (TermID, error)          // a real $SHELL -l -i
    Type(TermID, script string) error         // the command appears at the prompt
    Show(TermID) error                        // put it in the right slot
    Status(TermID) (running bool, exit int, err error)
    Close(TermID) error
}
```

Rex implements the port in production. A fake implements it in tests, as AGENTS.md
asks: no live Rex, tmux or shell. Option (3) is a second implementation of the same
port, so it remains the way out if Rex can't do this well. It also serves the non-Rex
case (see Q8).

## 3. Mockups

Colours: `✓` green, `●` yellow (it spins while running), `✗` red, `·` grey (queued),
`⊘` grey (skipped after a failure).

### 3.1 The picker on a message (`e`)

A holotable modal, anchored under the selected message the way the react picker is.

```
 ┃ deploy-bot · 14:02                                                    ⚙ agent
 ┃ Rebuild and check the mission CLI:
 ┃ │ cd go/mission
 ┃ │ go build ./... && go test ./internal/ui/holotable/...
 ┃ │ mission open <handle>
 ┃
 ┌ Run commands from #8213 · by deploy-bot (agent) ──────────── in ~/src/dotfiles ┐
 │ ▸ [x] 1  cd go/mission                                                          │
 │   [x] 2  go build ./... && go test ./internal/ui/holotable/...                  │
 │   [ ] 3  mission open <handle>                          ⚠ placeholder <handle>  │
 │                                                                                 │
 │ space toggle · a all · n none · i edit · c cwd · enter run 2 · A run all · esc  │
 └─────────────────────────────────────────────────────────────────────────────────┘
```

- `[ ]` rows with a placeholder can't run until you edit them (`i`). Enter and `A`
  skip them and say so in the footer.
- Flagged danger: `rm -rf ~/scratch   ⚠ deletes files` in red. The row stays checked;
  see Q4 for whether `A` should pause on it.
- If the message has exactly one command, `e` skips the picker and runs it straight
  away? (Q3.)

### 3.2 The running float, several commands

```
┌ run #8213 · ~/src/dotfiles · 2 of 3 ────────────────────────────────────────────────┐
│ COMMANDS             │ ~/src/dotfiles/go/mission ❯ go build ./... && go test ./inte │
│                      │ rnal/ui/holotable/...                                        │
│ ✓ cd go/mission      │ ok   mission.local/prototype/internal/ui/holotable  4.212s   │
│▸● go build ./... &&… │ === RUN   TestPickerSkipsPlaceholders                        │
│ · mission open <ha…  │ --- PASS: TestPickerSkipsPlaceholders (0.00s)                │
│                      │ █                                                            │
│                      │                                                              │
│                      │                                                              │
│ 0:03 · exit —        │                                                              │
├──────────────────────┴──────────────────────────────────────────────────────────────┤
│ j k hover · l/enter type in shell · r rerun · x stop · y yank · q close · ? keys     │
└─────────────────────────────────────────────────────────────────────────────────────┘
```

Focus starts on the rail. The right pane follows the hover. `l` or Enter moves focus
into the shell, so you can answer a prompt or type a follow-up. `ctrl+]` comes back to
the rail (Q7).

### 3.3 The running float, one command

```
┌ run #8213 · ~/src/dotfiles/go/mission · ● running 0:12 ───────────────────────────────┐
│ ~/src/dotfiles/go/mission ❯ go test ./...                                             │
│ ok   mission.local/prototype/internal/app/runs   1.802s                               │
│ ok   mission.local/prototype/internal/ui/holotable  4.212s                            │
│ █                                                                                     │
├───────────────────────────────────────────────────────────────────────────────────────┤
│ x stop · r rerun · y yank · q close        (the shell has focus: ctrl+] for these)    │
└───────────────────────────────────────────────────────────────────────────────────────┘
```

With one command, focus goes straight to the shell, since there's no rail to drive. The
header carries the status glyph and colour instead.

### 3.4 Status colours

```
 ✓ go build ./...            green   exited 0
 ● go test ./...             yellow  running (glyph spins; elapsed in the rail footer)
 ✗ make lint      exit 2     red     exited non-zero; exit code shown
 ✗ deploy         SIGINT     red     stopped with x, or killed
 · mission open …            grey    queued
 ⊘ git push                  grey    skipped: an earlier command failed (Q5)
```

### 3.5 Error states

```
┌ run #8213 ─────────────────────────────────────────────────────────┐
│ ✓ cd go/mission      │ ❯ make lint                                  │
│▸✗ make lint   exit 2 │ golangci-lint: 3 issues                      │
│ ⊘ git push           │ ❯ █                                          │
│                      │                                              │
│ stopped after 2/3: make lint exited 2 · R rerun from here           │
└────────────────────────────────────────────────────────────────────┘
```

Holotable flash-line errors (no float opens):

```
 ✗ no shell commands in this message            (e on a message without any)
 ✗ 1 command has a placeholder: edit it with i   (enter with only placeholder rows checked)
 ✗ rex float did not open: <rex error>          (new_layer failed; nothing ran)
 ✗ runs need Rex: REX_BLOCK is unset            (outside Rex, if Q8 says Rex only)
 ✗ #8213 belongs to mission m/foo on ec2-a; this is laptop   (Q6)
```

Rail-level errors on a row: `✗ shell would not start` (the block died before the
prompt), `✗ lost: the shell block was closed` (someone closed the block from Rex).

## 4. Keymap

`e` is taken: today it expands, collapses and pins a long message
(`actPin`, `keymap.go`). `E` edits your own message.

**Proposal:** `e` becomes "execute" on any message with commands. Expand and pin move
to `space`, which is unbound and is the usual fold key. (Alternative: `e` keeps pin,
and the run key is `!`, the shell-escape key in vim and less. See Q1.)

Holotable (normal mode):

| Key | Does |
|---|---|
| `e` | run commands from the selected message: picker, or run at once if it has one command |
| `space` | expand or collapse a long message, and pin it so (was `e`) |

Picker (a modal, so it swallows keys; `A` approve and `d` done don't reach the message):

| Key | Does |
|---|---|
| `j` `k` | move |
| `space` / `x` | toggle the row |
| `a` / `n` | check all / none |
| `i` | edit the row's script (one-line editor; `ctrl+e` opens `$EDITOR`) |
| `c` | change the working directory |
| `enter` | run the checked rows |
| `A` | run every runnable row, checked or not, with no further prompt |
| `esc` / `q` | cancel |

Run float, with focus on the rail:

| Key | Does |
|---|---|
| `j` `k` | hover a command; the right pane shows its shell |
| `l` / `enter` | focus the hovered shell (keys go to the shell) |
| `ctrl+]` | from the shell, back to the rail |
| `x` | stop the hovered command (SIGINT, then SIGKILL on a second `x`) |
| `r` | rerun the hovered command in its shell |
| `R` | rerun from the hovered command to the end |
| `y` | yank the hovered command's output |
| `p` | post a summary to the message's thread (Q9) |
| `q` | close; while anything runs, ask, or minimize (Q10) |
| `?` | keys |

## 5. Open questions, with recommended answers

1. **The `e` clash.** Move pin/expand to `space` and give `e` to run. Pin is a
   view toggle, run is the new verb, and the owner named `e`. *Recommend: yes.*
2. **What counts as a command.**
   - Fenced blocks tagged `bash`, `sh`, `shell`, `zsh` or `console`. *Recommend:* one
     block = one row, run as one script in one shell. A `cd` then carries to the next
     line, as the author meant.
   - `console` blocks: one row per `$ ` prompt, with `> ` continuation lines joined and
     output lines dropped.
   - Untagged fences: listed, but unchecked and marked `?`, so `A` skips them.
   - Inline `` `code` ``: not offered in v1.
   - Heredocs and `\` continuations stay inside their block, so they need no special
     case.
   - Placeholders such as `<id>`, `…`, `YOUR_X` and `$TODO`: the row can't run until
     edited.
3. **One command.** `e` runs it at once, with no picker. *Recommend:* yes for messages you
   wrote. For agent-written messages, still show the one-row picker so Enter is a
   deliberate confirmation (see Q4).
4. **Safety.** Selection is the confirmation, so it has to show who wrote the
   commands: the picker title says `by deploy-bot (agent)`. *Recommend:*
   - `A` runs everything runnable, with no extra prompt, as asked.
   - Rows that match a short danger list are flagged in red but not blocked: `rm -r`,
     `git push --force` or `-f`, `git reset --hard`, `git clean -f`, `dd`, `mkfs`,
     `sudo`, `curl|sh`, `kubectl delete`, `terraform apply`/`destroy`.
   - If any flagged row would run on an agent-written message, `A` turns into a
     one-key "y to run including 1 flagged" prompt.
   - Placeholder rows never run.
5. **Order and failure.** Run in order, one at a time, and stop on the first non-zero
   exit. The rest go `⊘` skipped, and `R` reruns from the hovered row. *Recommend:*
   parallel runs are out of v1. `x` sends SIGINT to the foreground job. Shells stay
   alive after their command ends, so you can type follow-ups.
6. **Where commands run.**
   - cwd: for a message labelled `mission.handle`, the mission's worktree (the cwd of
     its latest attempt, as `mission open` uses). Otherwise holotable's cwd. `c` in the
     picker changes it, and the float title always shows it.
   - env: your login shell's env plus `MISSION_RUN_FROM=<msg id>`, nothing secret
     added.
   - machine: the machine holotable runs on. If the mission's attempt is on another
     machine, show the error state, and in v2 offer to type `ssh -t <machine>` into
     the shell first. On a phone, holotable already runs on a host over SSH, so
     commands run there.
7. **Getting out of the shell pane.** Use `ctrl+]`, since every other key belongs to the
   shell, and Rex's own `ctrl+a h`/`l` pane focus works too. *Recommend:* `ctrl+]`,
   shown in the footer.
8. **Outside Rex** (holotable under tmux, in tests, `REX_BLOCK` unset). *Recommend for
   v1:* the picker works, and Enter says "runs need Rex", with `y` to yank the
   commands. In v2, the pty `Terminals` (option 3) runs them inside holotable as an
   overlay.
9. **Posting back.** Never automatic. `p` posts a reply in the message's thread with,
   per command, the status, the exit code, the duration and the last 20 lines of
   output in a fenced block. *Recommend:* opt-in `p` only.
10. **Close and reopen.**
    - `q` closes the float and its shells when all are finished.
    - While something runs, `q` minimizes the float (`set_layer_state minimized`).
      Pressing `e` again on the same message restores it: holotable finds the layer by
      its label `run #<msg>`.
    - The runs index (the spec files) also keeps the last 20 runs for `mission`
      tooling.
11. **Does the run outlive holotable?** With Rex terminals, yes: the shells are Rex
    blocks. The rail is its own process too, so quitting holotable leaves the float
    working. *Recommend:* yes. This is one of the reasons to put the terminals in Rex
    rather than in Go.
12. **Spike scope.** Before building on them, verify on a machine with Rex 1.0.1:
    - the block-swap API;
    - the split-ratio field;
    - the meaning of `last_exit`;
    - whether `rex events` reports a command finishing.

    *Recommend:* the owner runs `rex --help`, `rex block --help` and
    `rex api methods` (if that exists) and pastes the output, or allows
    `dl.superlogical.com` for this session.

## 6. Delivery plan (after approval)

1. `cmdscan` package: markdown → commands, with placeholders and danger. Table tests.
2. Picker modal and the keymap change (`e`/`space`), with holotable model tests.
3. The `Terminals` port, the rail model (fake terminals in tests), and the
   `mission holotable rail` subcommand.
4. The Rex implementation of `Terminals` plus the float launch, tested against the
   `rex_fake_test.go` fake extended with `send`, `send-key`, `block call process` and
   `block close`. Then a holo-drive tape or tmux screenshot of the picker.
5. The pty fallback and `p` post-back, if Q8 and Q9 say so.
