package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestTheComposerNamesWhoAnswers(t *testing.T) {
	t.Parallel()
	const channel = "m/dotfiles/demo"
	for _, size := range [][2]int{{160, 45}, {40, 24}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			t.Parallel()
			ctx, s := context.Background(), tempStore(t)
			for _, a := range []string{"ana/commander", "ana/trooper-demo-2"} {
				if err := s.RegisterActor(ctx, a, ""); err != nil {
					t.Fatal(err)
				}
			}
			post(t, s, bus.PostInput{Channel: "m/dotfiles/later", Author: "ana", Text: "soon"})
			step := post(t, s, bus.PostInput{Channel: channel, Author: "ana/captain-demo", Text: "S01 Build", Unfollowed: true})
			m := open(t, s, "ana", w, h)
			shows := func(when, want string) {
				t.Helper()
				if frame := strings.Join(assertFrame(t, m, w, h), "\n"); !strings.Contains(frame, want) {
					t.Fatalf("%s: no %q in\n%s", when, want, frame)
				}
			}
			visit := func(path string) {
				t.Helper()
				press(m, "esc", "esc", "esc")
				drain(m, m.openView(view{kind: entryChannel, path: path}))
				m.focus = PaneMain
				m.sync()
			}
			thread := func() {
				t.Helper()
				visit(channel)
				selectRoot(t, m, step.ID)
				press(m, "enter")
			}

			visit("m/dotfiles/later")
			shows("before the start", "Message the commander")
			visit(channel)
			shows("a running mission", "Message the captain")
			drain(m, m.startWriting(false))
			press(m, "h", "i")
			shows("a plain draft", "─ to the captain ─")
			m.setDraftText(m.mainKey, "@trooper-2 look")
			shows("a tag in the draft", "─ to trooper-2 ─")
			m.setDraftText(m.mainKey, "")

			hold := func(actor string) {
				t.Helper()
				if err := s.Hold(ctx, "ana/captain-demo", step.ID, actor); err != nil {
					t.Fatal(err)
				}
			}
			hold("ana/trooper-demo-2")
			thread()
			shows("a working trooper", "Reply to trooper-2")
			hold("")
			thread()
			shows("a finished step", "Reply to the captain")
			post(t, s, bus.PostInput{Re: step.ID, Author: "ana", Text: "@trooper-2 why?", Mentions: []string{"ana/trooper-demo-2"}})
			thread()
			shows("after a tag of a finished trooper", "Reply to trooper-2")
			drain(m, m.startWriting(true))
			press(m, "o", "k")
			shows("a plain reply", "─ to trooper-2 ─")
			visit("general")
			shows("another channel", "Message #general")
		})
	}
}
