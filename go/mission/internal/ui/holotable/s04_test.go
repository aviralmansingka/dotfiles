package holotable

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"mission.local/prototype/internal/ports/bus"
)

func inboxEntry(t *testing.T, s bus.Store, id int64) bus.InboxEntry {
	t.Helper()
	entries, err := s.Inbox(context.Background(), bus.InboxQuery{Actor: "aviral", Tags: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range entries {
		if en.Message.ID == id {
			return en
		}
	}
	t.Fatalf("no inbox entry for %d", id)
	return bus.InboxEntry{}
}

func TestS04InboxReasonsFiltersAndMarks(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	urgent := func(reason string) bus.Message {
		return post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: reason,
			Mentions: []string{"aviral"}, Reserved: true, Labels: map[string]string{"mission.reason": reason}})
	}
	mention := urgent(bus.ReasonDecision)
	reply := urgent(bus.ReasonFailure)
	channel := urgent(bus.ReasonCheckpoint)
	m := open(t, s, "aviral", 160, 45)
	press(m, "gi")
	if len(m.items) != 3 {
		t.Fatalf("items: %+v", m.items)
	}
	for i, reason := range []string{bus.ReasonDecision, bus.ReasonFailure, bus.ReasonCheckpoint} {
		if m.items[i].reason != reason || !m.items[i].unread || !strings.Contains(mainColumn(m), "["+reason+"]") {
			t.Fatalf("reason %s missing: %+v", reason, m.items)
		}
	}
	press(m, "m")
	if inboxEntry(t, s, mention.ID).ReadAt == nil || inboxEntry(t, s, reply.ID).ReadAt != nil {
		t.Fatal("single read changed wrong entries")
	}
	if m.items[0].msg.ID != reply.ID || m.items[2].msg.ID != mention.ID || m.items[m.mainCur].msg.ID != mention.ID {
		t.Fatal("unread-first sort lost selection")
	}
	press(m, "u")
	if inboxEntry(t, s, mention.ID).ReadAt != nil {
		t.Fatal("u did not clear the read mark")
	}
	press(m, "6")
	if len(m.items) != 1 || m.items[0].msg.ID != reply.ID {
		t.Fatal("failure reason filter")
	}
	press(m, "M") // through is by id across reasons, not just visible rows
	if inboxEntry(t, s, mention.ID).ReadAt == nil || inboxEntry(t, s, reply.ID).ReadAt == nil || inboxEntry(t, s, channel.ID).ReadAt != nil {
		t.Fatal("through read did not obey the selected id")
	}
	// A deliberate unread mark closes a drawn flyout rather than immediately
	// marking the reply read again through read-on-draw.
	press(m, "t", "u")
	if m.threadOpen || inboxEntry(t, s, reply.ID).ReadAt != nil {
		t.Fatal("flyout undid explicit unread")
	}
	press(m, "m", "U")
	if len(m.items) != 0 {
		t.Fatal("unread-only did not exclude read thread")
	}
	press(m, "7")
	if len(m.items) != 1 || m.items[0].msg.ID != channel.ID {
		t.Fatal("checkpoint reason filter")
	}
	press(m, "5")
	if len(m.items) != 0 {
		t.Fatal("mention reason filter ignored unread-only")
	}
	press(m, "U")
	if len(m.items) != 1 || m.items[0].msg.ID != mention.ID {
		t.Fatal("mention reason filter")
	}
	press(m, "1")
	if len(m.items) != 3 || m.items[0].msg.ID != channel.ID {
		t.Fatal("all-reasons unread-first")
	}
}

func TestChannelMarkUnread(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral", Text: "here"})
	root := post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "update", Mentions: []string{"aviral"}})
	m := open(t, s, "aviral", 120, 40)
	press(m, "t")
	if inboxEntry(t, s, root.ID).ReadAt == nil {
		t.Fatal("opening the thread did not mark the mention read")
	}
	press(m, "u")
	if m.threadOpen || inboxEntry(t, s, root.ID).ReadAt != nil {
		t.Fatal("u did not mark the selected message unread")
	}
}

func TestS04InboxOpensExactReplyAndTagsGroup(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "start"})
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "follow this"})
	if err := s.Follow(ctx, "aviral", bus.FollowTarget{Thread: root.ID}); err != nil {
		t.Fatal(err)
	}
	first := post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "first unseen"})
	second := post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "second unseen"})
	mine := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral", Text: "participating"})
	post(t, s, bus.PostInput{Re: mine.ID, Author: "other", Text: "reply to participant"})
	foreign := post(t, s, bus.PostInput{Channel: "elsewhere", Author: "other", Text: "not followed"})
	post(t, s, bus.PostInput{Re: foreign.ID, Author: "other", Text: "mention only", Mentions: []string{"aviral"}})
	m := open(t, s, "aviral", 160, 45)
	if m.tagsUnread != 3 {
		t.Fatalf("thread count = %d", m.tagsUnread)
	}
	press(m, "ctrl+h")
	selectSide(t, m, "Tags")
	if len(m.items) != 3 || m.items[0].msg.ID != root.ID || m.items[0].unseen != 2 || m.items[1].unseen != 1 {
		t.Fatalf("thread grouping: %+v", m.items)
	}
	if inboxEntry(t, s, first.ID).ReadAt != nil {
		t.Fatal("preview marked replies")
	}
	press(m, "gi", "3", "j", "enter")
	if m.view != (view{kind: entryChannel, path: "ops"}) || !m.threadOpen || m.threadID != root.ID || m.thread[m.threadCur].ID != second.ID {
		t.Fatalf("entry did not open exact channel/thread/reply: %s %d %d", m.Location(), m.threadID, m.threadCur)
	}
	if inboxEntry(t, s, first.ID).ReadAt == nil || inboxEntry(t, s, second.ID).ReadAt == nil || m.tagsUnread != 2 {
		t.Fatal("drawn replies did not clear thread count")
	}
}

func TestS04FollowToggleAndSidebar(t *testing.T) {
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "root"})
	m := openIdle(t, s, "aviral", 120, 35)
	check := func(want bus.FollowTarget, exists bool) {
		t.Helper()
		follows, err := s.Follows(context.Background(), "aviral")
		if err != nil || slices.Contains(follows, want) != exists {
			t.Fatalf("follows %+v: %v", follows, err)
		}
	}
	press(m, "f")
	check(bus.FollowTarget{Channel: "general"}, true)
	if !m.side[m.sideCur].followed || !strings.Contains(strings.Join(sidebarRows(m), "\n"), "★ # general") {
		t.Fatal("sidebar lacks followed channel")
	}
	press(m, "f")
	check(bus.FollowTarget{Channel: "general"}, false)
	press(m, "enter", "f")
	check(bus.FollowTarget{Thread: root.ID}, true)
	if !strings.Contains(strings.Join(sidebarRows(m), "\n"), "★ thread #1") {
		t.Fatal("sidebar lacks followed thread")
	}
	press(m, "ctrl+h", "G", "enter", "enter")
	if m.view.path != "general" || m.threadID != root.ID || !m.threadOpen {
		t.Fatal("followed sidebar thread did not open")
	}
	press(m, "f")
	check(bus.FollowTarget{Thread: root.ID}, false)
	// An explicit private-channel follow must also be findable.
	post(t, s, bus.PostInput{Channel: "private-room", Private: true, Author: "other", Text: "private"})
	if err := s.Follow(context.Background(), "aviral", bus.FollowTarget{Channel: "private-room"}); err != nil {
		t.Fatal(err)
	}
	drain(m, m.loadSidebar())
	found := false
	for _, row := range m.side {
		found = found || row.path == "private-room" && row.followed
	}
	if !found {
		t.Fatal("followed private channel missing from sidebar")
	}
}

// Collect the renderer's RawMsg without launching a terminal or a live Pi.
func collectRaw(m *Model, cmd tea.Cmd) string {
	out := ""
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case tea.RawMsg:
			out += msg.Msg.(string)
		default:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
	return out
}

func TestS04LiveMentionNotifications(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	post(t, s, bus.PostInput{Channel: "general", Author: "someone", Text: "also here"})
	post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "old mention", Mentions: []string{"aviral"}})
	m := open(t, s, "aviral", 120, 35)
	if got := collectRaw(m, m.Init()); got != "" {
		t.Fatalf("startup replayed old mentions: %q", got)
	}
	if err := s.Follow(context.Background(), "aviral", bus.FollowTarget{Channel: "general"}); err != nil {
		t.Fatal(err)
	}
	m.live = true
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.ctx = ctx
	wait := m.watch(m.head)
	post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "live mention", Mentions: []string{"aviral"}})
	arrival := wait().(liveMsg)
	if arrival.err != nil {
		t.Fatal(arrival.err)
	}
	m.live = false // only the first Wait belongs to this finite test
	_, cmd := m.Update(arrival)
	if got := collectRaw(m, cmd); got != "\a\x1b]9;Holotable: new mention\x1b\\" {
		t.Fatalf("live notification bytes %q", got)
	}
	_, cmd = m.Update(arrival)
	if got := collectRaw(m, cmd); got != "" {
		t.Fatalf("duplicate notification %q", got)
	}
	for _, in := range []bus.PostInput{
		{Channel: "general", Author: "other", Text: "other actor", Mentions: []string{"someone"}},
		{Channel: "general", Author: "aviral", Text: "self", Mentions: []string{"aviral"}},
		{Channel: "general", Author: "other", Text: "not a mention"},
	} {
		msg := post(t, s, in)
		_, cmd = m.Update(liveMsg{head: msg.ID})
		if got := collectRaw(m, cmd); got != "" {
			t.Fatalf("unexpected notification %q", got)
		}
	}
}

func TestS04NotificationSettings(t *testing.T) {
	for _, tc := range []struct{ json, want string }{
		{`{}`, "\a\x1b]9;Holotable: new mention\x1b\\"},
		{`{"bell":false}`, "\x1b]9;Holotable: new mention\x1b\\"},
		{`{"osc9":false}`, "\a"},
		{`{"bell":false,"osc9":false}`, ""},
	} {
		t.Run(tc.json, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "holotable.json")
			data := `{"version":1,"actors":{"aviral":{"notifications":` + tc.json + `}}}`
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv(StateEnv, path)
			m := open(t, tempStore(t), "aviral", 120, 35)
			// Live delivery can beat the asynchronous startup config read.
			settings := m.notifications
			m.stateLoaded, m.notifications = false, notificationSettings{}
			_, early := m.Update(notificationMsg{mentions: 1})
			if got := collectRaw(m, early); got != "" {
				t.Fatalf("notified before settings loaded: %q", got)
			}
			_, loaded := m.Update(stateMsg{state: actorState{Notifications: settings}})
			if got := collectRaw(m, loaded); got != tc.want {
				t.Fatalf("queued bytes %q, want %q", got, tc.want)
			}
			_, cmd := m.Update(notificationMsg{mentions: 1})
			if got := collectRaw(m, cmd); got != tc.want {
				t.Fatalf("bytes %q, want %q", got, tc.want)
			}
			drain(m, m.saveState())
			st, err := loadActorState(path, "aviral")
			if err != nil || !reflect.DeepEqual(st.Notifications, m.notifications) {
				t.Fatalf("save lost settings: %+v %v", st, err)
			}
		})
	}
}

type s04FailStore struct{ bus.Store }

func (s s04FailStore) MarkRead(context.Context, string, []int64) (int, error) {
	return 0, errors.New("read failed")
}
func (s s04FailStore) Unfollow(context.Context, string, bus.FollowTarget) error {
	return errors.New("follow failed")
}

func TestS04MutationErrorsStayVisible(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "decision", Mentions: []string{"aviral"}, Reserved: true, Labels: map[string]string{"mission.reason": bus.ReasonDecision}})
	m := open(t, s04FailStore{s}, "aviral", 120, 35)
	press(m, "gi", "m")
	if m.errs[srcRead] == nil || !m.items[0].unread {
		t.Fatal("failed mark hidden or applied")
	}
	press(m, "f")
	if m.errs[srcFollow] == nil {
		t.Fatal("failed follow hidden")
	}
}
