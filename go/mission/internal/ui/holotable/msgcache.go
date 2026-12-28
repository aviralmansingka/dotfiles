package holotable

import (
	"fmt"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

type renderKey struct {
	id                         int64
	w                          int
	dark                       bool
	grouped, selected, focused bool
	expanded, inThread         bool
	fold                       float64
	files                      int
	rev                        int64
	deleted                    bool
	quote, summary, tail       string
	reactions, labels          string
	thumb                      bool
	rich                       int
	found                      string
	raw                        bool
	chat                       bool
	bare                       bool
	mark                       string
}

const renderedMost = 4096

func (m *Model) cachedMessage(msg bus.Message, w int, l look) []string {
	if msg.ID == 0 {
		return m.message(msg, w, l)
	}
	k := renderKey{msg.ID, w, m.dark, l.grouped, l.selected, l.focused, m.expanded(msg.ID, l.selected || l.chat), l.inThread, 0, len(msg.Attachments), msg.Revision, msg.DeletedAt != nil, l.quote, l.summary, strings.Join(l.tail, "\x00"), "", "", m.thumbShown(msg.ID), m.rich.gen, strings.Join(m.foundIn(msg), "\x00"), m.raw[msg.ID], l.chat, l.bare, l.mark}
	if len(msg.Reactions) > 0 {
		k.reactions = fmt.Sprint(msg.Reactions)
	}
	if len(msg.Labels) > 0 {
		k.labels = fmt.Sprint(msg.Labels)
	}
	if msg.Labels["kind"] == "decision" && m.decided(msg) {
		k.labels += "\x00decided"
	}
	if s, ok := m.motion.folds[foldKey{msg.ID, l.inThread}]; ok {
		k.fold = s.pos
	}
	if lines, ok := m.rendered[k]; ok {
		return m.revealed(msg.ID, lines, l.grouped)
	}
	if m.rendered == nil || len(m.rendered) >= renderedMost {
		m.rendered = map[renderKey][]string{}
	}
	lines := m.message(msg, w, l)
	m.rendered[k] = lines
	return m.revealed(msg.ID, lines, l.grouped)
}
