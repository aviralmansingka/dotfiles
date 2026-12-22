package holotable

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

type outgoing struct {
	key string
	in  bus.PostInput
	at  time.Time
	id  int64
}

type (
	sentMsg struct {
		post *outgoing
		id   int64
		err  error
	}
	heldQuitMsg struct{}
)

func (m *Model) enqueue(key string, in bus.PostInput) tea.Cmd {
	waiting := m.nextOut(key) != nil
	post := &outgoing{key: key, in: in, at: now()}
	m.out = append(m.out, post)
	m.sentFrom = key
	if waiting {
		return nil
	}
	return m.deliver(post)
}

func (m *Model) nextOut(key string) *outgoing {
	for _, o := range m.out {
		if o.id == 0 && (key == "" || o.key == key) {
			return o
		}
	}
	return nil
}

func (m *Model) deliver(post *outgoing) tea.Cmd {
	ctx, s, in := m.ctx, m.store, post.in
	return func() tea.Msg {
		id, err := postResolved(ctx, s, in)
		return sentMsg{post: post, id: id, err: err}
	}
}

func (m *Model) applySent(v sentMsg) tea.Cmd {
	key := v.post.key
	if v.err != nil {
		m.quitting = false
		m.returnToDraft(key, v.err)
		if m.sentFrom == key {
			m.sentFrom = ""
			if m.mode == ModeNormal && (key == m.mainKey || key == m.threadKey) {
				return m.startWriting(key == m.threadKey)
			}
		}
		return nil
	}
	v.post.id = v.id
	if m.sentFrom == key {
		m.posted = v.id
	}
	m.tidy(key)
	if next := m.nextOut(key); next != nil {
		return m.deliver(next)
	}
	if m.quitting && m.nextOut("") == nil {
		return tea.Quit
	}
	return nil
}

func (m *Model) returnToDraft(key string, err error) {
	d := m.draft(key)
	d.err = err
	first := true
	var texts []string
	m.out = slices.DeleteFunc(m.out, func(o *outgoing) bool {
		if o.key != key || o.id != 0 {
			return false
		}
		if first {
			d.idem, first = o.in.IdempotencyKey, false
		}
		texts = append(texts, o.in.Text)
		d.files = append(slices.Clone(o.in.Attachments), d.files...)
		d.replyTo = cmp.Or(d.replyTo, o.in.ReplyTo)
		labels := maps.Clone(o.in.Labels)
		if labels == nil {
			labels = map[string]string{}
		}
		maps.Copy(labels, d.labels)
		d.labels = labels
		return true
	})
	var conflict *bus.IdempotencyConflict
	if errors.As(err, &conflict) {
		d.err = fmt.Errorf("already posted as message %d before this edit; enter posts the edited draft", conflict.OriginalID)
		d.idem = newIdem()
	}
	if e := m.editing; e != nil && e.key == key {
		e.stash = joinDrafts(texts, e.stash)
		return
	}
	m.setDraftText(key, joinDrafts(texts, m.draftText(key)))
}

func joinDrafts(texts []string, typed string) string {
	if strings.TrimSpace(typed) != "" {
		texts = append(texts, typed)
	}
	return strings.Join(texts, "\n")
}

func (m *Model) settleOutgoing() {
	m.out = slices.DeleteFunc(m.out, func(o *outgoing) bool {
		if o.id == 0 {
			return false
		}
		return o.key != m.mainKey && o.key != m.threadKey ||
			slices.ContainsFunc(m.posts, func(p posted) bool { return p.id == o.id }) && o.key == m.mainKey ||
			slices.ContainsFunc(m.thread, func(msg bus.Message) bool { return msg.ID == o.id })
	})
}

func (m *Model) outgoingRows(key string) ([]bus.Message, []string) {
	var rows []bus.Message
	var marks []string
	for _, o := range m.out {
		if key == "" || o.key != key {
			continue
		}
		rows = append(rows, bus.Message{Channel: o.in.Channel, Re: o.in.Re, ReplyTo: o.in.ReplyTo, Author: o.in.Author, Text: o.in.Text, Labels: o.in.Labels, CreatedAt: o.at})
		mark := ""
		if o.id == 0 {
			mark = "sending…"
			if n := len(o.in.Attachments); n > 0 {
				mark = "sending " + plural(n, "file", "files") + "…"
			}
			mark = m.pal.fg(m.pal.muted).Render(mark)
		}
		marks = append(marks, mark)
	}
	return rows, marks
}

func holdQuit(model tea.Model, msg tea.Msg) tea.Msg {
	if _, quit := msg.(tea.QuitMsg); quit {
		if m, ok := model.(*Model); ok && !m.quitting && m.nextOut("") != nil {
			return heldQuitMsg{}
		}
	}
	return msg
}
