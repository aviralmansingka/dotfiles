package holotable

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

const (
	// activityFirst is how many messages activity loads at start, as board's
	// poll of the newest 100; activityKeep is how many it holds, as board's
	// recent(state, 200).
	activityFirst = 100
	activityKeep  = 200
)

// activityFilter is the activity chips as a port filter.
func activityFilter(chips []chip, actors []bus.Actor) bus.ReadFilter {
	var f bus.ReadFilter
	for _, c := range chips {
		switch c.key {
		case "from":
			f.Author = c.val
			for _, a := range actors {
				if a.ID != c.val && shortName(a.ID) == c.val {
					f.Author = a.ID
				}
			}
		case "text":
			f.Text = c.val
		case "label":
			if k, v, ok := strings.Cut(c.val, "="); ok {
				if f.Labels == nil {
					f.Labels = map[string]string{}
				}
				f.Labels[k] = v
			} else {
				f.LabelKeys = append(f.LabelKeys, k)
			}
		}
	}
	return f
}

// loadActivity reads the newest messages across every channel through the
// chips' filter; a refresh reads only what is newer than the newest held.
// Reading activity never moves a read position.
func (m *Model) loadActivity(refresh bool) tea.Cmd {
	after := int64(0)
	if refresh && !m.loading && len(m.items) > 0 {
		after = m.items[len(m.items)-1].msg.ID
	} else if !refresh {
		m.items, m.loading, m.mainCur, m.posts = nil, true, 0, nil
	}
	m.seq++
	ctx, s, v, seq, chips := m.ctx, m.store, m.view, m.seq, slices.Clone(m.actChips)
	return func() tea.Msg {
		out := itemsMsg{loc: v.Location(), seq: seq, refresh: refresh}
		var actors []bus.Actor
		if slices.ContainsFunc(chips, func(c chip) bool { return c.key == "from" }) {
			var err error
			if actors, err = s.Actors(ctx); err != nil {
				out.err = err
				return out
			}
		}
		f := activityFilter(chips, actors)
		if after > 0 {
			f.After, f.Limit = after, activityKeep
		} else {
			head, err := s.Head(ctx)
			if err != nil || head == 0 {
				out.err = err
				return out
			}
			f.Before, f.Limit = head+1, activityFirst
		}
		msgs, err := s.Read(ctx, f)
		for _, msg := range msgs {
			out.items = append(out.items, item{msg: msg})
		}
		out.err = err
		return out
	}
}

// mergeActivity appends live messages, keeps the newest activityKeep, and
// follows the bottom when the newest message was selected.
func (m *Model) mergeActivity(fresh []item) {
	if len(fresh) == 0 {
		return
	}
	atBottom := len(m.items) == 0 || m.mainCur == len(m.items)-1
	selected := int64(0)
	if len(m.items) > 0 {
		selected = m.items[m.mainCur].msg.ID
	}
	last := int64(0)
	if len(m.items) > 0 {
		last = m.items[len(m.items)-1].msg.ID
	}
	for _, it := range fresh {
		if it.msg.ID > last {
			m.items = append(m.items, it)
		}
	}
	if extra := len(m.items) - activityKeep; extra > 0 {
		m.items = slices.Delete(m.items, 0, extra)
	}
	m.mainCur = len(m.items) - 1
	if !atBottom {
		for i, it := range m.items {
			if it.msg.ID <= selected {
				m.mainCur = i
			}
		}
	}
}

// boardDay is board's day divider label: today, yesterday, or "Mar 4, 2026".
func boardDay(t time.Time) string {
	switch {
	case sameDay(t, now()):
		return "today"
	case sameDay(t, now().AddDate(0, 0, -1)):
		return "yesterday"
	}
	return t.Local().Format("Jan 2, 2006")
}

// boardDivider is a faint day label followed by a hairline.
func (m *Model) boardDivider(t time.Time, w int) string {
	label := " " + boardDay(t) + " "
	return fit(m.pal.fg(m.pal.muted).Render(label)+m.pal.fg(m.pal.border).Render(strings.Repeat("─", max(0, w-lg.Width(label)-1))), w)
}

// continues is board's grouping rule: the same actor, channel and thread, on
// the same day, less than five minutes after the previous message.
func continues(prev *bus.Message, msg bus.Message) bool {
	if prev == nil {
		return false
	}
	gap := msg.CreatedAt.Sub(prev.CreatedAt)
	return prev.Author == msg.Author && prev.Channel == msg.Channel && prev.Re == msg.Re &&
		sameDay(prev.CreatedAt, msg.CreatedAt) && gap >= 0 && gap < groupWindow
}

// activityLines renders board's activity feed: oldest at the top, a day
// divider when the day changes, grouped runs, and each header naming where
// the message is: "in #ch", or "replied in #ch" for a reply.
func (m *Model) activityLines(w int) ([]string, []int, int, int) {
	empty := func(s string) ([]string, []int, int, int) {
		return []string{"", fit(" "+m.pal.fg(m.pal.muted).Render(s), w)}, nil, 0, 1
	}
	switch {
	case m.loading:
		return empty("loading…")
	case len(m.items) == 0 && len(m.actChips) > 0:
		return empty("nothing matches these filters")
	case len(m.items) == 0:
		return empty("nothing here yet: start a thread below")
	}
	focused := m.focus == PaneMain && m.mode == ModeNormal
	var lines []string
	heads := make([]int, 0, len(m.items))
	start, end := 0, 0
	var prev *bus.Message
	for i := range m.items {
		msg := m.items[i].msg
		span := len(lines)
		if prev == nil || !sameDay(prev.CreatedAt, msg.CreatedAt) {
			if prev != nil {
				lines = append(lines, "")
			}
			lines = append(lines, m.boardDivider(msg.CreatedAt, w))
			prev = nil
		}
		grouped := continues(prev, msg)
		if prev != nil && !grouped {
			lines = append(lines, "")
		}
		where := "in "
		if msg.Re != 0 {
			where = "replied in "
		}
		l := look{grouped: grouped, selected: i == m.mainCur, focused: focused,
			tail: []string{m.pal.fg(m.pal.muted).Render(where) + m.pal.fg(m.pal.link).Render("#"+channelName(msg.Channel))}}
		heads = append(heads, len(lines))
		lines = append(lines, m.message(msg, w, l)...)
		if i == m.mainCur {
			start, end = span, len(lines)
		}
		prev = &m.items[i].msg
	}
	m.mainRowLines = max(1, len(lines)/len(m.items))
	return lines, heads, start, end
}
