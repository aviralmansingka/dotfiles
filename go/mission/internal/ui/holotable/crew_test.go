package holotable

import (
	"context"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func crewStore(t *testing.T) (bus.Store, bus.Message) {
	t.Helper()
	s := tempStore(t)
	for _, a := range []string{"aviral/captain-holo-comms", "aviral/trooper-holo-comms-1", "ana", "aviral/captain-bus-store", "aviral/trooper-bus-store-1", "aviral/scout-bus-store-2"} {
		post(t, s, bus.PostInput{Channel: "general", Author: a, Text: "here"})
	}
	in := bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/captain-bus-store", Text: "@trooper-bus-store-1 take S02, ask @captain-holo-comms"}
	actors, err := s.Actors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if in.Mentions, err = bus.ResolveMentions(in.Channel, in.Author, in.Text, actors); err != nil {
		t.Fatal(err)
	}
	root := post(t, s, in)
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper-bus-store-1", Text: "on it @captain", Mentions: []string{"aviral/captain-bus-store"}})
	return s, root
}

func TestAMissionChannelShowsItsCrewByShortName(t *testing.T) {
	t.Parallel()
	s, _ := crewStore(t)
	m := openBusStore(t, s)
	main := mainColumn(m)
	for _, want := range []string{"CAP  captain  ", "@trooper-1  take S02, ask  @captain-holo-comms"} {
		if !strings.Contains(main, want) {
			t.Fatalf("#bus-store lacks %q:\n%s", want, main)
		}
	}
	if strings.Contains(main, "captain-bus-store") || strings.Contains(main, "trooper-bus-store-1") {
		t.Fatalf("#bus-store shows a full crew name:\n%s", main)
	}
	if pill := m.mentionStyle(false).Render("@trooper-1"); !strings.Contains(m.Render(), pill) {
		t.Fatal("the short mention is not a pill")
	}
	press(m, "enter")
	thread := threadColumn(m)
	if !strings.Contains(thread, "T01  trooper-1  ") || !strings.Contains(thread, "on it  @captain") {
		t.Fatalf("the thread lacks short names:\n%s", thread)
	}

	selectSide(t, m, "# general")
	if main := mainColumn(m); !strings.Contains(main, "captain-bus-store · bus-store  ") || !strings.Contains(main, "trooper-bus-store-1 · bus-store  ") {
		t.Fatalf("#general does not show full names:\n%s", main)
	}
}

func TestCompletionInAMissionChannelOffersItsCrewFirst(t *testing.T) {
	t.Parallel()
	s, root := crewStore(t)
	m := openBusStore(t, s)
	inserts := func() []string {
		if m.comp == nil {
			return nil
		}
		var out []string
		for _, c := range m.comp.cands {
			out = append(out, c.insert)
		}
		return out
	}
	press(m, "i", "@")
	if got := inserts(); len(got) < 3 || !slices.Equal(got[:3], []string{"captain", "scout-2", "trooper-1"}) || !slices.Contains(got, "captain-holo-comms") {
		t.Fatalf("@ in #bus-store: %q, want its captain, then its crew, then the rest", got)
	}
	press(m, "cap")
	if got := inserts(); !slices.Equal(got, []string{"captain", "captain-holo-comms"}) {
		t.Fatalf("@cap in #bus-store: %q", got)
	}
	press(m, "tab", "hi", "enter")
	got := last(t, s, bus.ReadFilter{Channel: "m/dotfiles/bus-store"})
	if got.Text != "@captain hi" || !slices.Equal(got.Mentions, []string{"aviral/captain-bus-store"}) {
		t.Fatalf("stored %q %v", got.Text, got.Mentions)
	}

	press(m, "esc", "k", "r", "@scout-2", " ", "look", "enter")
	reply := last(t, s, bus.ReadFilter{Thread: root.ID})
	if reply.Text != "@scout-2 look" || !slices.Equal(reply.Mentions, []string{"aviral/scout-bus-store-2"}) {
		t.Fatalf("thread reply stored %q %v", reply.Text, reply.Mentions)
	}

	general := open(t, s, "aviral/commander", 160, 45)
	selectSide(t, general, "# general")
	press(general, "enter", "i", "@cap")
	if general.comp == nil || general.comp.cands[0].insert != "captain-bus-store" {
		t.Fatalf("@cap in #general: %+v", general.comp)
	}
}
