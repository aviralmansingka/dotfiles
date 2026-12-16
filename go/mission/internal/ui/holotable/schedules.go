package holotable

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

type (
	schedulesMsg struct {
		list []bus.Schedule
		err  error
	}
	scheduledMsg struct {
		key, text string
		sch       bus.Schedule
		err       error
	}
	schedChangedMsg struct{ err error }
)

type schedEdit struct {
	sch  bus.Schedule
	time bool
}

var laterPresets = []struct{ label, when string }{
	{"In 30 min", "30m"},
	{"In 1 h", "1h"},
	{"Tomorrow 9:00", "tomorrow 9:00"},
}

func (m *Model) loadSchedules() tea.Cmd {
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		list, err := s.Schedules(ctx, bus.ScheduleFilter{Author: actor})
		return schedulesMsg{list, err}
	}
}

func (m *Model) applySchedules(v schedulesMsg) tea.Cmd {
	m.errs[srcSchedules] = v.err
	if v.err != nil {
		return nil
	}
	m.schedules = slices.DeleteFunc(v.list, bus.Schedule.Done)
	slices.SortStableFunc(m.schedules, func(a, b bus.Schedule) int { return a.NextAt.Compare(*b.NextAt) })
	m.showSchedules()
	m.rebuildSide()
	return nil
}

func (m *Model) showSchedules() {
	if m.view.kind != entryScheduled {
		return
	}
	var sel int64
	if m.mainCur < len(m.items) {
		sel = m.items[m.mainCur].msg.ID
	}
	m.items, m.loading, m.posts = nil, false, nil
	for _, s := range m.schedules {
		m.items = append(m.items, item{msg: bus.Message{ID: -s.ID, Author: s.Author, Channel: s.Channel, Re: s.Re,
			Text: s.Text, Labels: s.Labels, CreatedAt: *s.NextAt}})
	}
	m.mainCur = clampMove(0, 0, len(m.items))
	for i, it := range m.items {
		if it.msg.ID == sel {
			m.mainCur = i
		}
	}
}

func (m *Model) selectedSchedule() (bus.Schedule, bool) {
	if m.view.kind != entryScheduled || m.mainCur >= len(m.items) {
		return bus.Schedule{}, false
	}
	for _, s := range m.schedules {
		if -s.ID == m.items[m.mainCur].msg.ID {
			return s, true
		}
	}
	return bus.Schedule{}, false
}

func (m *Model) scheduleKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.view.kind != entryScheduled || m.focus != PaneMain || m.pending != "" || m.help {
		return nil, false
	}
	switch msg.String() {
	case "x":
		return m.cancelSchedule(), true
	case "e":
		return m.startSchedEdit(false), true
	case "t":
		return m.startSchedEdit(true), true
	}
	return nil, false
}

func scheduleBlocks(act action) bool {
	switch act {
	case actReply, actReplyQuote, actReact, actEdit, actDelete, actLabel, actPin, actYank, actYankCmd,
		actOpenFile, actYankFile, actViewFile, actFollow, actMarkRead, actMarkUnread, actMarkThrough, actToggleThread, actUnchip:
		return true
	}
	return false
}

func (m *Model) openScheduleActions() {
	s, ok := m.selectedSchedule()
	if !ok {
		return
	}
	m.actions = &actionSheet{title: fmt.Sprintf("Scheduled s%d", s.ID), items: []sheetItem{
		{"Cancel", m.cancelSchedule},
		{"Edit text", func() tea.Cmd { return m.startSchedEdit(false) }},
		{"Change time", func() tea.Cmd { return m.startSchedEdit(true) }},
	}}
}

func (m *Model) cancelSchedule() tea.Cmd {
	s, ok := m.selectedSchedule()
	if !ok {
		return nil
	}
	ctx, st, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		_, err := st.CancelSchedule(ctx, actor, s.ID)
		return schedChangedMsg{err}
	}
}

func (m *Model) startSchedEdit(retime bool) tea.Cmd {
	s, ok := m.selectedSchedule()
	if !ok {
		return nil
	}
	m.mode, m.schedEdit = ModeLabel, &schedEdit{sch: s, time: retime}
	m.filter.Reset()
	if retime {
		m.filter.Prompt = "time "
		m.filter.Placeholder = fmt.Sprintf("send s%d at: 30m, 17:00, tomorrow 9:00", s.ID)
	} else {
		m.filter.Prompt = "text "
		m.filter.SetValue(s.Text)
	}
	return m.filter.Focus()
}

func (m *Model) schedEditKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "enter":
		e, value := m.schedEdit, strings.TrimSpace(m.filter.Value())
		m.schedEdit = nil
		m.closeLabel()
		if msg.String() == "esc" || value == "" {
			return nil
		}
		text, at := e.sch.Text, *e.sch.NextAt
		if e.time {
			var err error
			if at, err = bus.ParseWhen(value, now()); err != nil {
				m.flash = err.Error()
				return nil
			}
		} else {
			text = value
		}
		return m.reschedule(e.sch, text, at)
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

func (m *Model) reschedule(s bus.Schedule, text string, at time.Time) tea.Cmd {
	in := bus.ScheduleInput{Author: s.Author, Channel: s.Channel, Re: s.Re, Text: text, Labels: s.Labels, At: at,
		Every: time.Duration(s.EverySecs) * time.Second, Times: s.TimesLeft}
	if s.Until != nil {
		in.Until = *s.Until
	}
	if err := bus.ValidSchedule(in); err != nil {
		m.flash = err.Error()
		return nil
	}
	ctx, st, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		if err := checkMentions(ctx, st, in); err != nil {
			return schedChangedMsg{err}
		}
		if _, err := st.CancelSchedule(ctx, actor, s.ID); err != nil {
			return schedChangedMsg{err}
		}
		_, err := st.Schedule(ctx, in)
		return schedChangedMsg{err}
	}
}

func checkMentions(ctx context.Context, s bus.Store, in bus.ScheduleInput) error {
	actors, err := s.Actors(ctx)
	if err != nil {
		return err
	}
	_, err = bus.ResolveMentions(in.Author, in.Text, append(actors, bus.Actor{ID: in.Author}))
	return err
}

func cutField(s string) (string, string) {
	s = strings.TrimLeft(s, " \t\n")
	i := strings.IndexAny(s, " \t\n")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimLeft(s[i:], " \t\n")
}

func (m *Model) later(name string, d *draft, thread bool, args string) tea.Cmd {
	when, body := cutField(args)
	if when == "tomorrow" {
		var clock string
		clock, body = cutField(body)
		when += " " + clock
	}
	switch {
	case body == "":
		d.err = errors.New("/later WHEN TEXT: 30m, 17:00 or tomorrow 9:00, then the message")
		return nil
	case len(d.files) > 0:
		d.err = errors.New("/later cannot send attachments")
		return nil
	}
	at, err := bus.ParseWhen(when, now())
	if err != nil {
		d.err = err
		return nil
	}
	in := bus.ScheduleInput{Author: m.actor, Text: body, Labels: d.labels, At: at}
	if thread {
		in.Re = m.threadRoot()
	} else {
		in.Channel = m.view.path
	}
	if err := bus.ValidSchedule(in); err != nil {
		d.err = err
		return nil
	}
	d.sending, d.err = true, nil
	ctx, s, text := m.ctx, m.store, m.draftText(name)
	return func() tea.Msg {
		if err := checkMentions(ctx, s, in); err != nil {
			return scheduledMsg{key: name, text: text, err: err}
		}
		sch, err := s.Schedule(ctx, in)
		return scheduledMsg{key: name, text: text, sch: sch, err: err}
	}
}

func (m *Model) applyScheduled(v scheduledMsg) tea.Cmd {
	d := m.drafts[v.key]
	if d == nil {
		return nil
	}
	d.sending, d.err = false, v.err
	if v.err != nil {
		return nil
	}
	if m.draftText(v.key) == v.text {
		m.setDraftText(v.key, "")
		d.labels = nil
	}
	m.tidy(v.key)
	m.flash = fmt.Sprintf("scheduled s%d for %s", v.sch.ID, clock(*v.sch.NextAt))
	return m.loadSchedules()
}

func (m *Model) openLater(thread bool) tea.Cmd {
	ta, name := &m.composer, m.mainKey
	if thread {
		ta, name = &m.reply, m.threadKey
	}
	if name == "" {
		return nil
	}
	if strings.TrimSpace(ta.Value()) == "" {
		m.flash = "write a message to send later"
		return nil
	}
	var items []sheetItem
	for _, p := range laterPresets {
		items = append(items, sheetItem{p.label, func() tea.Cmd {
			d := m.draft(name)
			if d.sending {
				return nil
			}
			return m.later(name, d, thread, p.when+" "+strings.TrimSpace(ta.Value()))
		}})
	}
	m.actions = &actionSheet{title: "Send later", items: items}
	return nil
}

func (m *Model) scheduledRows(thread bool, w int) []string {
	var rows []string
	faint := m.pal.fg(m.pal.faint)
	for _, s := range m.schedules {
		mine := !thread && m.view.kind == entryChannel && s.Re == 0 && s.Channel == m.view.path ||
			thread && m.threadOpen && s.Re != 0 && s.Re == m.threadRoot()
		if mine {
			rows = append(rows, fit("  "+faint.Render("⏲ "+clock(*s.NextAt)+" · "+firstLine(s.Text)), w))
		}
	}
	return rows
}

func (m *Model) updateSchedules(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case schedulesMsg:
		return m.applySchedules(v), true
	case scheduledMsg:
		return m.applyScheduled(v), true
	case schedChangedMsg:
		if v.err != nil {
			m.flash = v.err.Error()
		}
		return m.loadSchedules(), true
	}
	return nil, false
}
