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
	actInsert
	actFold
	actNextUnread
	actPrevUnread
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
	closing(bind("General", actEscape, "esc", "close help, leave insert mode", "esc")),
	bind("General", actInsert, "i", "insert mode in the composer", "i"),
	bind("Focus", actFocusNext, "tab / ctrl+l", "focus the next pane", "tab", "ctrl+l"),
	bind("Focus", actFocusPrev, "shift+tab / ctrl+h", "focus the previous pane", "shift+tab", "ctrl+h"),
	bind("Focus", actOpen, "enter", "open a channel or thread; fold a section", "enter"),
	bind("Focus", actToggleThread, "t", "toggle the thread flyout", "t"),
	bind("Move", actDown, "j / down", "down", "j", "down"),
	bind("Move", actUp, "k / up", "up", "k", "up"),
	bind("Move", actTop, "gg", "top", "g g"),
	bind("Move", actBottom, "G", "bottom", "G"),
	bind("Move", actHalfDown, "ctrl+d", "half a page down", "ctrl+d"),
	bind("Move", actHalfUp, "ctrl+u", "half a page up", "ctrl+u"),
	bind("Channels", actFold, "za", "fold or unfold the sidebar section", "z a"),
	bind("Channels", actNextUnread, "]", "next channel with unread", "]"),
	bind("Channels", actPrevUnread, "[", "previous channel with unread", "["),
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
// unfinished sequence. It returns the sequence prefix to keep.
func resolve(pending string, msg tea.KeyPressMsg) (action, string) {
	k := msg.String()
	if pending != "" {
		for _, b := range Keymap {
			if b.Enabled() && slices.Contains(b.Keys(), pending+" "+k) {
				return b.action, ""
			}
		}
	}
	for _, b := range Keymap {
		if key.Matches(msg, b.Binding) {
			return b.action, ""
		}
	}
	for _, b := range Keymap {
		for _, seq := range b.Keys() {
			if strings.HasPrefix(seq, k+" ") {
				return actNone, k
			}
		}
	}
	return actNone, ""
}
