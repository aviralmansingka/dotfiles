package bustest

import (
	"context"
	"slices"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func watches(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "root"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "bo", Text: "posted, so followed"})
	channel, thread := bus.FollowTarget{Channel: "ops"}, bus.FollowTarget{Thread: root.ID}
	noErr(t, s.Follow(ctx, "bo", channel))
	noErr(t, s.Follow(ctx, "cy/pi", thread))
	if got := ok(s.Watches(ctx, "bo")).get(t); !slices.Equal(got, []bus.FollowTarget{channel}) {
		t.Fatalf("bo watches = %+v", got)
	}
	if got := ok(s.Follows(ctx, "bo")).get(t); !slices.Equal(got, []bus.FollowTarget{channel, thread}) {
		t.Fatalf("bo follows = %+v", got)
	}
	if got := ok(s.Watches(ctx, "ana")).get(t); len(got) != 0 {
		t.Fatalf("a post made ana watch: %+v", got)
	}
	noErr(t, s.Follow(ctx, "bo", thread))
	if got := ok(s.Watches(ctx, "bo")).get(t); !slices.Equal(got, []bus.FollowTarget{channel, thread}) {
		t.Fatalf("bo watches after a thread watch = %+v", got)
	}

	byAgent := post(t, s, bus.PostInput{Re: root.ID, Author: "dee/pi", Text: "an agent reply"})
	byPerson := post(t, s, bus.PostInput{Re: root.ID, Author: "ana", Text: "a person's reply"})
	got := inboxIDs(t, s, bus.InboxQuery{Actor: "cy/pi", Tags: true, UnreadOnly: true})
	if !eq(got, []int64{byPerson.ID}) {
		t.Fatalf("watching agent's tags = %v (agent reply %d)", got, byAgent.ID)
	}

	noErr(t, s.Unfollow(ctx, "cy/pi", thread))
	if got := ok(s.Watches(ctx, "cy/pi")).get(t); len(got) != 0 {
		t.Fatalf("after unwatch = %+v", got)
	}
	post(t, s, bus.PostInput{Re: root.ID, Author: "ana", Text: "quiet now"})
	if got := inboxIDs(t, s, bus.InboxQuery{Actor: "cy/pi", UnreadOnly: true}); !eq(got, []int64{byPerson.ID}) {
		t.Fatalf("unwatched agent still hears the thread: %v", got)
	}
}
