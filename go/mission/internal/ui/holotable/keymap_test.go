package holotable

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

var viewKinds = []entryKind{entryChannel, entryInbox, entryTags, entryFollowThread, entryBoard}

func TestRenames(t *testing.T) {
	m := seeded(t, 100, 80)
	press(m, "ctrl+k")
	jump := shownLabels(m)
	press(m, "esc")
	for _, labels := range [][]string{jump, sidebarRows(m)} {
		text := strings.Join(labels, "\n")
		if !strings.Contains(text, "Board") || !strings.Contains(text, "Tags") || strings.Contains(text, "Tasks") || strings.Contains(text, "Threads") {
			t.Errorf("view labels: %v", labels)
		}
	}
	for _, step := range []struct{ keys, location string }{{"gb", "board"}, {"gt", "tags"}, {"ctrl+o", "board"}} {
		press(m, step.keys)
		if m.Location() != step.location || viewKey(m.view) != step.location || m.focus != PaneMain {
			t.Errorf("%s opened %q, want %s", step.keys, m.Location(), step.location)
		}
	}
	for _, kind := range viewKinds {
		m.view.kind = kind
		press(m, "?")
		for _, old := range []string{"Tasks", "Threads", "prototype", "state tab"} {
			if strings.Contains(ansi.Strip(m.helpBox()), old) {
				t.Errorf("%s help still shows %q", m.Location(), old)
			}
		}
		press(m, "esc")
	}
}

func TestRestoreRenamedViews(t *testing.T) {
	for old, want := range map[string]string{"tasks": "board", "threads": "tags"} {
		s := tempStore(t)
		m := openIdle(t, s, DemoUser, 100, 40)
		if err := saveActorState(m.statePath, DemoUser, actorState{View: old}); err != nil {
			t.Fatal(err)
		}
		again := openIdle(t, s, DemoUser, 100, 40)
		if again.Location() != want {
			t.Errorf("restored %s as %s", old, again.Location())
		}
	}
}

func TestKeymapScope(t *testing.T) {
	for _, b := range Keymap {
		if !b.Enabled() || len(b.Keys()) == 0 || b.action == actNone || b.Scope != nil && len(b.Scope) == 0 {
			t.Errorf("missing key, action or scope: %v", b.Help())
		}
		for _, kind := range b.Scope {
			if !slices.Contains(viewKinds, kind) {
				t.Errorf("unknown view %d for %v", kind, b.Help())
			}
		}
	}
	for _, kind := range viewKinds {
		v := view{kind: kind}
		seen := map[string]action{}
		for _, b := range v.bindings() {
			for _, k := range b.Keys() {
				if _, ok := seen[k]; ok {
					t.Errorf("view %d: duplicate key %s", kind, k)
				}
				seen[k] = b.action
				pending := ""
				var act action
				for _, word := range strings.Fields(k) {
					act, pending = v.resolve(pending, keyMsgs(word)[0])
				}
				if act != b.action {
					t.Errorf("view %d: %s resolves to %d, want %d", kind, k, act, b.action)
				}
			}
		}
		want := map[string]action{"x": actUnchip, "backspace": actUnchip, "t": actToggleThread, "u": actMarkUnread, "R": actReplyQuote, "r": actReply, "f": actFollow}
		if kind == entryBoard {
			want = map[string]action{"x": actStop, "backspace": actUnchip, "t": actRetry, "u": actResume, "R": actRestart, "O": actOpenActor, "v": actReview, "o": actGoLink}
		}
		for k, act := range want {
			if seen[k] != act {
				t.Errorf("view %d: %s = %d, want %d", kind, k, seen[k], act)
			}
		}
		if kind != entryInbox && seen["1"] != actNone {
			t.Errorf("view %d: bound inbox reason", kind)
		}
	}
}

func TestKeymapHelp(t *testing.T) {
	m := seeded(t, 100, 90)
	for _, kind := range viewKinds {
		m.view.kind = kind
		press(m, "?")
		if !m.help {
			t.Fatal("? did not open help")
		}
		var got, want []string
		for _, row := range strings.Split(ansi.Strip(m.helpBox()), "\n") {
			line := strings.Trim(row, " │")
			if strings.HasSuffix(line, "close this help") {
				continue
			}
			label, _, ok := strings.Cut(line, "  ")
			if ok {
				got = append(got, label)
			}
		}
		for _, b := range Keymap {
			if b.Scope != nil && !slices.Contains(b.Scope, kind) {
				continue
			}
			var keys []string
			for _, k := range b.Keys() {
				keys = append(keys, strings.Join(strings.Fields(k), ""))
			}
			want = append(want, strings.Join(keys, " / "))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("view %d: help %q, want %q", kind, got, want)
		}
		press(m, "esc")
	}
}

func TestPrototypeKeysGone(t *testing.T) {
	m, _, _ := boardAt(t, 160, 45)
	press(m, "/", "channel:bus-store", "enter")
	for _, key := range []string{"", "enter"} {
		press(m, key)
		before := m.Render()
		for _, k := range "cCrnfbuaRpXhl123456789Otvx" {
			if strings.ContainsRune("cCrnfbapXhl123456789", k) {
				if act, _ := m.view.resolve("", keyMsgs(string(k))[0]); act != actNone {
					t.Errorf("%c still bound to %d", k, act)
				}
			}
			if press(m, string(k)) || m.Render() != before || m.pending != "" || m.flash != "" {
				t.Fatalf("%c changed the Board: %s", k, statusRow(m))
			}
		}
	}
	press(m, "backspace")
	if len(m.boardChips) != 0 {
		t.Fatal("backspace did not remove the chip")
	}
}
