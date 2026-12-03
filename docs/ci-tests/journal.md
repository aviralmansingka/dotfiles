# journal (md-log / lesson / focus-buffer) — CI test doc

## Purpose

This suite guards the lesson-journal domain — `md-log.ts`, `lesson.ts`,
and `focus-buffer.ts` under `pi/.pi/agent/extensions/`.

## What the suite covers

- **L1 — journal resolution (#231).** `resolveJournalPath` reads the
  session file at every event. A session switch (`/resume`, `/new`,
  `/fork`) starts a new journal. Later lessons, quizzes, and probes never
  reach the old journal or the old probe log. `PI_LESSON_JOURNAL` wins.
- **L1 — probe routing.** Probe-stage checks land in a separate probe log,
  whatever the journal's name. A probe never appends the journal itself.
- **L2 — entry formatters (#234).** `escapeLabel` escapes `*`, `_`, and
  `` ` `` in option labels. `demoteHeadings` moves body headings one level
  down, caps at `######`, and never makes a seventh hash. Entry stamps
  carry the date. Entries append in conversation order, with `---` rules
  between them.
- **L3 — commands.** The suite registers `/lessons`, `/probes`, and
  `/extract` plus the `ctrl+h` shortcut. `/extract`'s prompt names the
  journal, the vault propositions directory (`PI_VAULT_DIR`, else
  `~/vault`), and the professor skill contract.
- **Views.** `presentLesson` shows the node buffer first; `openNodeView`
  rebuilds a lost node buffer and shows the overview before the first lesson.
- **Buffer naming and the editor socket.** `nodeSlug` collapses separators
  and case, so one node keeps one buffer. focus-buffer takes the editor's
  RPC socket only from `NVIM_LISTEN_ADDRESS` and probes it with
  `nvim --server <sock> --remote-expr 1`; an unset variable or a dead
  socket fails cleanly. Show/focus round trips run against a fake nvim; a
  never-shown node buffer reports missing, and an RPC failure surfaces as a
  failed update, never a throw.
- **Off-switch and classification.** `PI_DISABLE_FOCUS_BUFFER=1` returns
  before any nvim call, and the readiness poll then returns false within
  its budget. `isEditorMissing` counts only the no-editor classes (no
  `NVIM_LISTEN_ADDRESS`, no live RPC socket, disabled); a missing buffer or
  a failed update is not a missing editor.

## How to run

```sh
npm install --prefix /tmp/jr-jiti jiti@2 typebox@1.3.27
export JITI_PATH=/tmp/jr-jiti/node_modules/jiti/lib/jiti.cjs \
       NODE_PATH=/tmp/jr-jiti/node_modules
node pi/.pi/agent/extensions/md-log.test.mjs
node pi/.pi/agent/extensions/lesson.test.mjs
node pi/.pi/agent/extensions/focus-buffer.test.mjs
```

The tests install a fake `nvim` shell binary on `PATH` and point
`NVIM_LISTEN_ADDRESS` at a temp socket path before each editor call. They
save and restore the environment in `finally` and never grep source text.

## Runtime and SLA

| File | Typical runtime | Budget |
|------|-----------------|--------|
| `md-log.test.mjs` | ~1.8 s | < 5 s |
| `lesson.test.mjs` | ~0.2 s | < 5 s |
| `focus-buffer.test.mjs` | ~1.2 s | < 5 s |

The domain finishes in about 3 s, against a 30 s budget. The tests run
offline.

## Coverage result

Combined `c8` coverage over the three source files (baseline: 77%, 89%,
and 54% statements):

- `md-log.ts` — 98% statements, 86% branches, 100% functions.
- `lesson.ts` — 100% statements, 85% branches, 100% functions.
- `focus-buffer.ts` — 97% statements, 85% branches, 100% functions.

## Known gaps

- `openNodeView` and `presentLesson` keep a "journal" fallback mode for a
  headless run with an openable editor. No test seam sets the 4 s retry
  poll, so the suite does not reach this mode.
- `openJournalInEditor` and `openProbesInEditor` launch through
  `nvim-open`'s `openEditor`; the journal suite does not drive them, and
  the subagents doc owns the editor-launch coverage.
