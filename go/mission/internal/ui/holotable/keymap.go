package holotable

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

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
	actInsert
	actNoComposer
	actFold
	actNextUnread
	actPrevUnread
	actGoInbox
	actGoBoard
	actGoTags
	actInboxReason
	actFilter
	actUnchip
	actGoLink
	actHistoryBack
	actOpenActor
	actReview
	actRetry
	actStop
	actResume
	actRestart
	actReply
	actReplyQuote
	actFollow
	actMarkRead
	actMarkUnread
	actMarkThrough
	actInboxUnread
	actJump
	actGoChannel
	actProfile
	actYank
	actYankCmd
)

type viewScope []entryKind

var (
	global    viewScope
	messages  = viewScope{entryChannel, entryInbox, entryTags, entryFollowThread}
	inboxOnly = viewScope{entryInbox}
	boardOnly = viewScope{entryBoard}
)

type Binding struct {
	key.Binding
	Scope      viewScope
	Group      string
	ClosesHelp bool
	action     action
}

func bind(scope viewScope, group string, act action, desc string, keys ...string) Binding {
	var labels []string
	for _, k := range keys {
		labels = append(labels, strings.ReplaceAll(k, " ", ""))
	}
	return Binding{Binding: key.NewBinding(key.WithKeys(keys...), key.WithHelp(strings.Join(labels, " / "), desc)), Scope: scope, Group: group, action: act}
}

func closing(b Binding) Binding { b.ClosesHelp = true; return b }

var Keymap = []Binding{
	closing(bind(global, "General", actHelp, "toggle this help", "?")),
	closing(bind(global, "General", actBack, "back: close help or detail pane, else quit", "q")),
	bind(global, "General", actQuit, "quit, from anywhere", "ctrl+c"),
	closing(bind(global, "General", actEscape, "close help; stop writing; clear message filters", "esc")),
	bind(global, "General", actProfile, "switch the acting profile, or type a new one", "ctrl+a"),
	bind(messages, "Write", actInsert, "write in the composer; in a thread, its reply", "i"),
	bind(messages, "Write", actReply, "reply in the selected message's thread", "r"),
	bind(messages, "Write", actReplyQuote, "reply quoting the selected message", "R"),
	bind(global, "Focus", actFocusNext, "focus the next pane", "tab", "ctrl+l"),
	bind(global, "Focus", actFocusPrev, "focus the previous pane", "shift+tab", "ctrl+h"),
	bind(global, "Focus", actOpen, "open the selection or fold a section", "enter"),
	bind(messages, "Focus", actToggleThread, "toggle the thread flyout", "t"),
	bind(global, "Move", actDown, "down", "j", "down"),
	bind(global, "Move", actUp, "up", "k", "up"),
	bind(global, "Move", actTop, "top", "g g"),
	bind(global, "Move", actBottom, "bottom", "G"),
	bind(global, "Move", actHalfDown, "half a page down", "ctrl+d"),
	bind(global, "Move", actHalfUp, "half a page up", "ctrl+u"),
	bind(global, "Channels", actFold, "fold or unfold the sidebar section", "z a"),
	bind(global, "Channels", actNextUnread, "open the next channel with unread", "]"),
	bind(global, "Channels", actPrevUnread, "open the previous channel with unread", "["),
	bind(global, "Views", actJump, "jump to a channel, thread, actor or view", "ctrl+k", "ctrl+p"),
	bind(global, "Views", actGoInbox, "go to Inbox", "g i"),
	bind(global, "Views", actGoTags, "go to Tags", "g t"),
	bind(global, "Views", actGoBoard, "go to Board", "g b"),
	bind(global, "Views", actGoChannel, "focus the channels to pick one (j/k, enter)", "g c"),
	bind(messages, "Views", actYank, "yank the selected message id (OSC 52)", "y"),
	bind(messages, "Views", actYankCmd, "yank its mission read ID command", "y y"),
	bind(messages, "Views", actFilter, "filter: by: label:k=v text: (Inbox: reason:)", "/"),
	bind(messages, "Views", actUnchip, "remove the last filter chip", "x", "backspace"),
	bind(global, "Views", actHistoryBack, "back to the previous place (no forward: ctrl+i is tab)", "ctrl+o"),
	bind(inboxOnly, "Inbox and follows", actMarkRead, "mark selected inbox entry read", "m"),
	bind(inboxOnly, "Inbox and follows", actMarkThrough, "mark all entries through selected id read", "M"),
	bind(messages, "Inbox and follows", actMarkUnread, "mark selected inbox entry unread", "u"),
	bind(inboxOnly, "Inbox and follows", actInboxUnread, "toggle unread-only inbox", "U"),
	bind(inboxOnly, "Inbox and follows", actInboxReason, "all / mention / thread / channel", "1", "2", "3", "4"),
	bind(inboxOnly, "Inbox and follows", actInboxReason, "decision / failure / checkpoint", "5", "6", "7"),
	bind(messages, "Inbox and follows", actFollow, "follow sidebar channel or selected thread", "f"),
	bind(boardOnly, "Board", actFilter, "filter: channel: label: owner: for:", "/"),
	bind(boardOnly, "Board", actUnchip, "remove the last filter chip", "backspace"),
	bind(boardOnly, "Board", actNoComposer, "show where to write a reply", "i"),
	bind(boardOnly, "Board", actGoLink, "open the step's thread", "o"),
	bind(boardOnly, "Board", actOpenActor, "open the actor's session", "O"),
	bind(boardOnly, "Board", actReview, "accept the checkpoint", "v"),
	bind(boardOnly, "Board", actRetry, "reopen the mission", "t"),
	bind(boardOnly, "Board", actStop, "stop the mission", "x"),
	bind(boardOnly, "Board", actResume, "resume the mission", "u"),
	bind(boardOnly, "Board", actRestart, "restart the step", "R"),
}

func (v view) bindings() []Binding {
	out := make([]Binding, 0, len(Keymap))
	for _, b := range Keymap {
		if b.Enabled() && (b.Scope == nil || slices.Contains(b.Scope, v.kind)) {
			out = append(out, b)
		}
	}
	return out
}

func keyGroups(bindings []Binding) []string {
	var groups []string
	for _, b := range bindings {
		if !slices.Contains(groups, b.Group) {
			groups = append(groups, b.Group)
		}
	}
	return groups
}

func (v view) helpFooter() string {
	var keys []string
	for _, b := range v.bindings() {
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

func (v view) resolve(pending string, msg tea.KeyPressMsg) (action, string) {
	k := msg.String()
	prefix := ""
	act := actNone
	for _, b := range v.bindings() {
		for _, seq := range b.Keys() {
			if pending != "" && seq == pending+" "+k {
				return b.action, ""
			}
			if strings.HasPrefix(seq, k+" ") {
				prefix = k
			}
		}
		if key.Matches(msg, b.Binding) {
			act = b.action
		}
	}
	return act, prefix
}
