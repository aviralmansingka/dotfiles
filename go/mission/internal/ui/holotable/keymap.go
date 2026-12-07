package holotable

import "strings"

// action is what one binding does. The keymap table below is the only place
// that maps keys to actions, and the help overlay is rendered from it, so the
// help cannot drift from the bindings.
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
)

// Binding is one row of the keymap: the keys that trigger it, the group it is
// listed under in the help overlay, and its description. A key of several
// printable characters, such as "gg", is a sequence typed in normal mode.
type Binding struct {
	Keys   []string
	Group  string
	Desc   string
	action action
}

// Keymap is the holotable keymap in help order.
var Keymap = []Binding{
	{Keys: []string{"?"}, Group: "General", Desc: "toggle this help", action: actHelp},
	{Keys: []string{"q"}, Group: "General", Desc: "back: close help or thread, else quit", action: actBack},
	{Keys: []string{"ctrl+c"}, Group: "General", Desc: "quit", action: actQuit},
	{Keys: []string{"esc"}, Group: "General", Desc: "close help, leave insert mode", action: actEscape},
	{Keys: []string{"i"}, Group: "General", Desc: "insert mode in the composer", action: actInsert},
	{Keys: []string{"tab", "ctrl+l"}, Group: "Focus", Desc: "focus the next pane", action: actFocusNext},
	{Keys: []string{"shift+tab", "ctrl+h"}, Group: "Focus", Desc: "focus the previous pane", action: actFocusPrev},
	{Keys: []string{"enter"}, Group: "Focus", Desc: "open: channel to main, message to thread", action: actOpen},
	{Keys: []string{"t"}, Group: "Focus", Desc: "toggle the thread pane", action: actToggleThread},
	{Keys: []string{"j", "down"}, Group: "Move", Desc: "down", action: actDown},
	{Keys: []string{"k", "up"}, Group: "Move", Desc: "up", action: actUp},
	{Keys: []string{"gg"}, Group: "Move", Desc: "top", action: actTop},
	{Keys: []string{"G"}, Group: "Move", Desc: "bottom", action: actBottom},
	{Keys: []string{"ctrl+d"}, Group: "Move", Desc: "half a page down", action: actHalfDown},
	{Keys: []string{"ctrl+u"}, Group: "Move", Desc: "half a page up", action: actHalfUp},
}

// keyGroups lists the help groups in the order the overlay shows them.
func keyGroups() []string {
	var groups []string
	seen := map[string]bool{}
	for _, b := range Keymap {
		if !seen[b.Group] {
			seen[b.Group] = true
			groups = append(groups, b.Group)
		}
	}
	return groups
}

// KeyLabel is how the help overlay writes a binding's keys.
func (b Binding) KeyLabel() string { return strings.Join(b.Keys, " / ") }

var keyIndex = func() map[string]action {
	idx := map[string]action{}
	for _, b := range Keymap {
		for _, k := range b.Keys {
			idx[k] = b.action
		}
	}
	return idx
}()

// isSequence reports whether k is a multi-key sequence such as "gg", as opposed
// to a named key such as "ctrl+d" or "enter".
func isSequence(k string) bool {
	return len(k) > 1 && !strings.Contains(k, "+") && !namedKeys[k]
}

var namedKeys = map[string]bool{"esc": true, "enter": true, "tab": true, "down": true, "up": true}

// resolve maps one key press to an action, given the keys typed so far in an
// unfinished sequence. It returns the pending prefix to keep.
func resolve(pending, key string) (action, string) {
	if pending != "" {
		if act, ok := keyIndex[pending+key]; ok {
			return act, ""
		}
	}
	if act, ok := keyIndex[key]; ok {
		return act, ""
	}
	if len([]rune(key)) == 1 {
		for k := range keyIndex {
			if isSequence(k) && strings.HasPrefix(k, key) {
				return actNone, key
			}
		}
	}
	return actNone, ""
}
