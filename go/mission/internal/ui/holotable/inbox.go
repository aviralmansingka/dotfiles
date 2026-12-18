package holotable

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"mission.local/prototype/internal/ports/bus"
)

var inboxReasons = []string{"", bus.ReasonMention, bus.ReasonThread, bus.ReasonChannel, bus.ReasonDecision, bus.ReasonFailure, bus.ReasonCheckpoint}

func threadRoot(msg bus.Message) int64 {
	if msg.Re != 0 {
		return msg.Re
	}
	return msg.ID
}

func fetchInbox(ctx context.Context, s bus.Store, actor string, v view, reason string) itemsMsg {
	out := itemsMsg{loc: v.Location()}
	if v.kind == entryFollowThread {
		id, err := strconv.ParseInt(v.path, 10, 64)
		if err != nil {
			out.err = err
			return out
		}
		msgs, err := chatMessages(ctx, s, bus.ReadFilter{Thread: id})
		out.items, out.err = groupThreads(msgs, actor), err
		return out
	}
	q := bus.InboxQuery{Actor: actor, UnreadOnly: v.kind == entryThreads, Tags: v.kind == entryThreads}
	if v.kind == entryInbox {
		q.Reason = reason
		q.Tags = reason == bus.ReasonMention && !bus.IsAgent(actor)
	}
	entries, err := chatInbox(ctx, s, q)
	out.err = err
	if err != nil {
		return out
	}
	if v.kind == entryInbox {
		for _, en := range entries {
			out.items = append(out.items, item{msg: en.Message, reason: en.Reason, unread: en.ReadAt == nil})
		}
		out.items = filterInbox(out.items, false, "")
		return out
	}
	roots := map[int64]int{}
	for _, en := range entries {
		root := threadRoot(en.Message)
		i, ok := roots[root]
		if !ok {
			msgs, err := chatMessages(ctx, s, bus.ReadFilter{Thread: root, Limit: 1})
			if err != nil {
				out.err = err
				return out
			}
			if len(msgs) == 0 {
				continue
			}
			i = len(out.items)
			roots[root] = i
			out.items = append(out.items, item{msg: msgs[0], reason: bus.ReasonThread, unread: true})
		}
		out.items[i].unseen++
	}
	watches, err := s.Watches(ctx, actor)
	if err != nil {
		out.err = err
		return out
	}
	for _, w := range watches {
		if w.Thread == 0 {
			continue
		}
		if i, ok := roots[w.Thread]; ok {
			out.items[i].watched = true
			continue
		}
		msgs, err := chatMessages(ctx, s, bus.ReadFilter{Thread: w.Thread, Limit: 1})
		if err != nil {
			out.err = err
			return out
		}
		if len(msgs) > 0 {
			out.items = append(out.items, item{msg: msgs[0], watched: true})
		}
	}
	return out
}

func filterInbox(items []item, unread bool, reason string) []item {
	out := items[:0]
	for _, it := range items {
		if (!unread || it.unread) && (reason == "" || reason == it.reason) {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b item) int {
		if a.unread != b.unread {
			if a.unread {
				return -1
			}
			return 1
		}
		return 0 // keep the port's chronological order within each group
	})
	return out
}

func (m *Model) openInboxEntry() tea.Cmd {
	msg := m.items[m.mainCur].msg
	if hiddenEvent(msg) && msg.Re == 0 {
		return m.markInbox(actMarkRead)
	}
	m.wantSel, m.wantOpen, m.wantReply = threadRoot(msg), true, msg.ID
	m.threadOpen = false
	return m.goView(view{kind: entryChannel, path: msg.Channel})
}

type inboxMarkedMsg struct{ err error }

func (m *Model) markInbox(act action) tea.Cmd {
	if m.view.kind != entryInbox || m.focus != PaneMain || len(m.items) == 0 {
		return nil
	}
	// An explicit unread mark must not be undone by the still-drawn flyout.
	// The next deliberate thread open can mark its replies again.
	m.threadOpen = false
	ctx, s, actor, id := m.ctx, m.store, m.actor, m.items[m.mainCur].msg.ID
	return func() tea.Msg {
		var err error
		switch act {
		case actMarkUnread:
			_, err = s.MarkUnread(ctx, actor, []int64{id})
		case actMarkThrough:
			_, err = s.MarkReadThrough(ctx, actor, id)
		default:
			_, err = s.MarkRead(ctx, actor, []int64{id})
		}
		return inboxMarkedMsg{err}
	}
}

type followedMsg struct{ err error }

// f in the sidebar selects a channel; in a message pane it selects a thread.
func (m *Model) toggleFollow() tea.Cmd {
	var target bus.FollowTarget
	switch {
	case m.focus == PaneSidebar && m.sideCur < len(m.side):
		row := m.side[m.sideCur]
		if row.kind == entryChannel {
			target.Channel = row.path
		}
		if row.kind == entryFollowThread {
			target.Thread, _ = strconv.ParseInt(row.path, 10, 64)
		}
	case m.focus == PaneThread && len(m.thread) > 0:
		target.Thread = m.thread[0].ID
	case m.focus == PaneMain && len(m.items) > 0:
		msg := m.items[m.mainCur].msg
		target.Thread = msg.ID
		if msg.Re != 0 {
			target.Thread = msg.Re
		}
	}
	if target == (bus.FollowTarget{}) {
		return nil
	}
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		// Query the port here, not the sidebar cache: rapid toggles and
		// follows from other processes must use the current subscription.
		watches, err := s.Watches(ctx, actor)
		if err == nil {
			if slices.Contains(watches, target) {
				err = s.Unfollow(ctx, actor, target)
			} else {
				err = s.Follow(ctx, actor, target)
			}
		}
		return followedMsg{err}
	}
}

// Nil means enabled, so old state files retain the default notifications.
type notificationSettings struct {
	Bell *bool `json:"bell,omitempty"`
	OSC9 *bool `json:"osc9,omitempty"`
}

type notificationMsg struct {
	mentions int
	err      error
}

func (m *Model) checkMentions(after, through int64) tea.Cmd {
	if through <= after {
		return nil
	}
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		entries, err := chatInbox(ctx, s, bus.InboxQuery{Actor: actor, Reason: bus.ReasonMention, After: after, Tags: true})
		out := notificationMsg{err: err}
		for _, en := range entries {
			if en.Message.ID <= through && en.Message.Author != actor {
				out.mentions++
			}
		}
		return out
	}
}

func mentionNotification(settings notificationSettings) tea.Cmd {
	seq := ""
	if settings.Bell == nil || *settings.Bell {
		seq += "\a"
	}
	if settings.OSC9 == nil || *settings.OSC9 {
		// Static text never interpolates untrusted message/author control bytes.
		// ST terminates OSC without ringing a bell when bell is disabled.
		seq += "\x1b]9;Holotable: new mention\x1b\\"
	}
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}

func (m *Model) inboxFilterLabel() string {
	scope, reason := "all", m.inboxReason
	if m.inboxUnread {
		scope = "unread"
	}
	if reason == "" {
		reason = "all reasons"
	}
	label := fmt.Sprintf("%s · %s (U / 1–7)", scope, reason)
	if m.snoozed > 0 {
		label += fmt.Sprintf(" · %d snoozed", m.snoozed)
	}
	return label
}
