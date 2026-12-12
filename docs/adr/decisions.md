# Holotable Board

The Board replaces Tasks. Tags replaces Threads. `g b` opens the Board. `g t` opens Tags.
Messages, the flyout, and followed threads keep the term “thread”.

Key dispatch and `?` use the same view scope. Global keys work in every view.
On the Board, `x` stops the mission, `t` reopens it, `u` resumes it, and `R` restarts the step.
`v` accepts the pending checkpoint only after the general confirms a note.
Backspace removes a filter chip. `a` has no binding.
In message views, `x` also removes a chip, `t` toggles the thread flyout,
`u` marks an inbox entry unread, and `R` quotes a message in a reply.

The Board is a read-only exception to “Only the CLI reads the ledger”.
It reads the vault, bus, and tracker in process to avoid repeated CLI calls and JSON decoding.
Only the `mission` CLI changes mission state.

The Board groups steps in the order the general checks them: blocked, failed, stuck, stopped,
running, retrying, ready, just finished, queued.
