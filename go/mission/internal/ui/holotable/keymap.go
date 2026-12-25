package holotable

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// action is what one binding does. The Keymap table below is the only place
// that maps keys to actions, and the help overlay, footer included, is
// rendered from it, so the help cannot drift from the bindings.
type action int

const (
	actNone action = iota
	actHelp
	actBack
	actQuit
	actEscape
	actFocusNext
	actFocusPrev
	actDown
	actUp
	actTop
	actBottom
	actHalfDown
	actHalfUp
	actOpen
	actToggleThread
	actDrawer
	actInsert
	actFold
	actNextUnread
	actPrevUnread
	actGoInbox
	actGoTasks
	actGoClones
	actGoMissions
	actTabPrev
	actTabNext
	actTabN
	actFilter
	actUnchip
	actGoLink
	actHistoryBack
	actClaim
	actRelease
	actRenew
	actBlock
	actUnblock
	actReopen
	actCancel
	actReply
	actReplyQuote
	actFollow
	actMarkRead
	actMarkUnread
	actMarkThrough
	actSnooze
	actDone
	actInboxUnread
	actJump
	actSearch
	actGoChannel
	actProfile
	actYank
	actYankCmd
	actOpenFile
	actYankFile
	actYankRaw
	actViewFile
	actPin
	actRaw
	actRun
	actEdit
	actDelete
	actReact
	actLabel
	actApprove
	actSendBack
	actOpenAgent
	actAnswer
	actDecisions
	actArchived
	actWriteHelp // a help row for a composer key; it resolves from no key
)

// Binding is one row of the keymap: a Bubbles key binding (keys plus help
// text), the help group it is listed under, and its action. A key written
// with spaces, such as "g g", is a sequence typed one key at a time.
type Binding struct {
	key.Binding
	Group string
	// ClosesHelp marks the bindings the help overlay's footer lists.
	ClosesHelp bool
	action     action
}

func bind(group string, act action, label, desc string, keys ...string) Binding {
	return Binding{Binding: key.NewBinding(key.WithKeys(keys...), key.WithHelp(label, desc)), Group: group, action: act}
}

func closing(b Binding) Binding { b.ClosesHelp = true; return b }

// Keymap is the holotable keymap in help order.
var Keymap = []Binding{
	closing(bind("General", actHelp, "?", "toggle this help", "?")),
	closing(bind("General", actBack, "q", "back: close help or thread, else quit", "q")),
	bind("General", actQuit, "ctrl+c", "quit, from anywhere", "ctrl+c"),
	closing(bind("General", actEscape, "esc", "close help; stop writing; clear the filter", "esc")),
	bind("General", actProfile, "ctrl+a", "switch the acting profile, or type a new one", "ctrl+a"),
	bind("General", actInsert, "i", "write in the composer; in a thread, its reply", "i"),
	// r and R are the task actions' keys too: in the tasks view they
	// release and reopen. The composer's keys act only while it has the
	// cursor; these rows list them.
	bind("Write", actWriteHelp, "r", "reply in the selected message's thread"),
	bind("Write", actWriteHelp, "R", "reply quoting the selected message"),
	bind("Write", actWriteHelp, "enter", "send; with a list open, pick"),
	bind("Write", actWriteHelp, "alt+enter", "new line; shift+enter too"),
	bind("Write", actWriteHelp, "@ / #", "complete an actor or a channel"),
	bind("Write", actWriteHelp, "tab / ↑ ↓", "pick or move in the list"),
	bind("Write", actWriteHelp, "ctrl+e", "edit the draft in $EDITOR"),
	bind("Write", actWriteHelp, "/label k=v", "label the draft (k= removes)"),
	bind("Write", actWriteHelp, "/new PATH", "create a channel (--private)"),
	bind("Write", actWriteHelp, "/attach PATH", "attach files to the draft; x drops the last"),
	bind("Write", actWriteHelp, "/later WHEN TEXT", "send later: 30m, 17:00, tomorrow 9:00; hold ➤"),
	bind("Write", actWriteHelp, "/later every R", "repeat TEXT: 2h, day 17:00, weekday 9:00"),
	bind("Focus", actFocusNext, "tab / ctrl+l", "focus the next pane", "tab", "ctrl+l"),
	bind("Focus", actFocusPrev, "shift+tab / ctrl+h", "focus the previous pane", "shift+tab", "ctrl+h"),
	bind("Focus", actOpen, "enter", "open a channel, thread or image; fold a section", "enter"),
	bind("Focus", actToggleThread, "t", "toggle the thread flyout", "t"),
	bind("Focus", actWriteHelp, "m", "maximize or restore the open thread"),
	bind("Focus", actDrawer, "ctrl+b / \\", "channels: focus them; narrow, the ≡ drawer", "ctrl+b", "\\"),
	bind("Focus", actWriteHelp, "h l / 1–4", "narrow drawer: Channels, Inbox, Threads, Tasks"),
	bind("Move", actDown, "j / down", "down", "j", "down"),
	bind("Move", actUp, "k / up", "up", "k", "up"),
	bind("Move", actTop, "gg", "top", "g g"),
	bind("Move", actBottom, "G", "bottom", "G"),
	bind("Move", actHalfDown, "ctrl+d", "half a page down", "ctrl+d"),
	bind("Move", actHalfUp, "ctrl+u", "half a page up", "ctrl+u"),
	bind("Channels", actFold, "za", "fold or unfold the sidebar section, or a long message", "z a"),
	bind("Channels", actNextUnread, "]", "open the next channel with unread", "]"),
	bind("Channels", actPrevUnread, "[", "open the previous channel with unread", "["),
	bind("Channels", actArchived, ".", "show or hide archived channels", "."),
	bind("Channels", actWriteHelp, "A", "archive or restore the selected channel"),
	bind("Projects", actWriteHelp, "+", "new project: a name, a repo, and which missions"),
	bind("Projects", actWriteHelp, "I", "import projects from Linear"),
	bind("Projects", actWriteHelp, "space / X", "mark a row, or every finished mission"),
	bind("Projects", actWriteHelp, "A", "archive or restore the marks, row or project"),
	bind("Views", actJump, "ctrl+k / ctrl+p", "jump to a channel, thread, actor or view", "ctrl+k", "ctrl+p"),
	bind("Views", actSearch, "ctrl+f", "search every message; enter jumps to it in its thread", "ctrl+f"),
	bind("Views", actGoInbox, "gi", "go to the inbox", "g i"),
	bind("Views", actGoChannel, "gc", "focus the channels to pick one (j/k, enter)", "g c"),
	bind("Views", actYank, "y", "yank the selected message id (OSC 52)", "y"),
	bind("Views", actYankCmd, "yy", "yank its mission read ID command", "y y"),
	bind("Views", actYankFile, "ya", "yank its attachment's stored path (1–9 picks)", "y a"),
	bind("Views", actYankRaw, "Y", "yank its raw text", "Y"),
	bind("Views", actViewFile, "gv", "view its attachment here (1–9 picks); a tap on 📎 too", "g v"),
	bind("Views", actOpenFile, "gf", "open its attachment in the default app (1–9 picks)", "g f"),
	bind("Views", actPin, "space", "expand or collapse a long message, and pin it so", "space"),
	bind("Views", actRaw, "zr", "show its raw text, or render it again", "z r"),
	bind("Messages", actRun, "e", "run its shell commands: pick, then enter", "e"),
	bind("Messages", actReact, "+", "react: 1–6, or ←/→ and enter; click a pill too", "+"),
	bind("Messages", actEdit, "E", "edit your message; enter saves, esc cancels", "E"),
	bind("Messages", actDelete, "D", "delete your message, after y to confirm", "D"),
	bind("Messages", actLabel, "L", "toggle a label: blocked, done or k=v", "L"),
	bind("Messages", actOpenAgent, "O", "open its agent in Rex: focus, maximize or revive", "O"),
	bind("Decisions", actAnswer, "a", "answer this thread's decision", "a"),
	bind("Decisions", actDecisions, "gd", "decisions from every mission", "g d"),
	bind("Decisions", actWriteHelp, "1–9 / space", "in decisions: pick or toggle"),
	bind("Decisions", actWriteHelp, "# / i", "a note after #, or your own words"),
	bind("Decisions", actWriteHelp, "[ ] / h l / A", "tabs; rail; show answered"),
	bind("Checkpoints", actApprove, "A", "approve the selected checkpoint post, with a note", "A"),
	bind("Checkpoints", actSendBack, "V", "ask for changes: the step starts over with your note", "V"),
	bind("Scheduled", actWriteHelp, "x / e / t / r", "cancel, edit text, change time, repeat"),
	bind("Scheduled", actWriteHelp, "enter", "sheet: Cancel, Edit, Change time/repeat"),
	bind("Inbox and follows", actMarkRead, "m", "mark selected inbox entry read", "m"),
	bind("Inbox and follows", actMarkThrough, "M", "mark all entries through selected id read", "M"),
	bind("Inbox and follows", actMarkUnread, "u", "mark selected inbox entry unread (outside tasks)"),
	bind("Inbox and follows", actSnooze, "s", "snooze the inbox entry: 1h, 17:00, tomorrow 9:00", "s"),
	bind("Inbox and follows", actDone, "d", "done: mark the inbox entry read and drop it", "d"),
	bind("Inbox and follows", actInboxUnread, "U", "toggle unread-only inbox", "U"),
	bind("Inbox and follows", actWriteHelp, "1–4", "inbox: all / mentions only / thread / channel"),
	bind("Inbox and follows", actWriteHelp, "5–7", "inbox: decision / failure / checkpoint"),
	bind("Inbox and follows", actFollow, "f", "watch or unwatch the channel or thread", "f"),
	bind("Views", actGoTasks, "gt", "go to tasks", "g t"),
	bind("Views", actGoClones, "gl", "go to clones: agent lanes, tokens, cost", "g l"),
	bind("Clones", actWriteHelp, "[ ]", "step through the selected lane's turns"),
	bind("Clones", actWriteHelp, "h l / - + / 0", "pan, zoom, fit the time axis"),
	bind("Clones", actWriteHelp, "w", "today, 7 days or all; enter opens a day"),
	bind("Clones", actWriteHelp, "enter / c", "unfold or fold finished lanes"),
	bind("Views", actGoMissions, "gm", "go to missions (m: a step's model, E: spec edits)", "g m"),
	bind("Views", actWriteHelp, "f", "on missions: find by ticket or title"),
	bind("Views", actWriteHelp, "s / S / u", "on a mission: start, stop, resume"),
	bind("Views", actWriteHelp, "R / X", "on a mission: retry its step or reopen it, cancel"),
	bind("Views", actWriteHelp, "n / D", "on missions: define one in $EDITOR, edit its brief"),
	bind("Views", actFilter, "/", "filter by: label: text: reason:; words search", "/"),
	bind("Views", actUnchip, "x / backspace", "drop the last chip, /attach file or link preview", "x", "backspace"),
	bind("Views", actGoLink, "o", "open the task's thread", "o"),
	bind("Views", actHistoryBack, "ctrl+o", "back to the previous place (no forward: ctrl+i is tab)", "ctrl+o"),
	bind("Tasks", actTabPrev, "h", "previous state tab", "h"),
	bind("Tasks", actTabNext, "l", "next state tab", "l"),
	bind("Tasks", actTabN, "1–9", "state tab by number, open to all", "1", "2", "3", "4", "5", "6", "7", "8", "9"),
	bind("Task actions", actClaim, "c", "claim", "c"),
	bind("Task actions", actRelease, "r", "release the claim…", "r"),
	bind("Task actions", actRenew, "n", "renew the lease", "n"),
	bind("Task actions", actBlock, "b", "block for a person…", "b"),
	bind("Task actions", actUnblock, "u", "accept, resume or unblock…", "u"),
	bind("Task actions", actReopen, "R", "retry the step or reopen the mission…", "R"),
	bind("Task actions", actCancel, "X", "cancel the mission…", "X"),
}

// keyGroups lists the help groups in the order the overlay shows them.
func keyGroups() []string {
	var groups []string
	for _, b := range Keymap {
		if !slices.Contains(groups, b.Group) {
			groups = append(groups, b.Group)
		}
	}
	return groups
}

// helpFooter is the overlay's last line, built from the bindings that close it.
func helpFooter() string {
	var keys []string
	for _, b := range Keymap {
		if b.ClosesHelp {
			keys = append(keys, b.Help().Key)
		}
	}
	return strings.Join(keys, " · ") + "  close this help"
}

func binding(act action) Binding {
	for _, b := range Keymap {
		if b.action == act {
			return b
		}
	}
	return Binding{}
}

// resolve maps one key press to an action, given the first key of an
// unfinished sequence. It returns the sequence prefix to keep: a key that
// acts on its own and also starts a sequence, as y and y y, keeps itself.
func resolve(pending string, msg tea.KeyPressMsg) (action, string) {
	k := msg.String()
	if pending != "" {
		for _, b := range Keymap {
			if b.Enabled() && slices.Contains(b.Keys(), pending+" "+k) {
				return b.action, ""
			}
		}
	}
	prefix := ""
	for _, b := range Keymap {
		for _, seq := range b.Keys() {
			if strings.HasPrefix(seq, k+" ") {
				prefix = k
			}
		}
	}
	for _, b := range Keymap {
		if key.Matches(msg, b.Binding) {
			return b.action, prefix
		}
	}
	return actNone, prefix
}
