package holotable

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

type searchMsg struct {
	seq   int
	query string
	hits  []bus.SearchHit
	err   error
}

func (m *Model) startSearch(query string) tea.Cmd {
	m.found = nil
	m.showMain()
	m.mode, m.jump = ModeJump, &jumpList{search: true}
	m.filter.Reset()
	m.filter.Prompt = "⌕ "
	m.filter.Placeholder = "search: words, in:#channel from:@actor has:file|link before: after:"
	m.filter.SetValue(query)
	m.filter.CursorEnd()
	return tea.Batch(m.filter.Focus(), m.runSearch())
}

func (m *Model) runSearch() tea.Cmd {
	j := m.jump
	query := strings.TrimSpace(m.filter.Value())
	q, err := bus.ParseSearch(query, now())
	if err != nil {
		j.shown, j.sel, j.note = nil, 0, ""
		if query != "" {
			j.note = err.Error()
		}
		return nil
	}
	m.seq++
	ctx, s, seq := m.ctx, m.store, m.seq
	return func() tea.Msg {
		hits, err := s.Search(ctx, q)
		return searchMsg{seq: seq, query: query, hits: hits, err: err}
	}
}

func (m *Model) applySearch(v searchMsg) tea.Cmd {
	j := m.jump
	if j == nil || !j.search || v.seq < j.seq || v.query != strings.TrimSpace(m.filter.Value()) {
		return nil
	}
	j.seq, j.shown, j.sel, j.note = v.seq, nil, 0, ""
	if v.err != nil {
		j.note = v.err.Error()
		return nil
	}
	q, _ := bus.ParseSearch(v.query, now())
	terms := strings.Join(bus.SearchTerms(q.Text), " ")
	for _, h := range v.hits {
		if hiddenEvent(h.Message) {
			continue
		}
		snippet := clean(h.Snippet)
		if snippet == "" {
			snippet = firstLine(h.Message.Text)
		}
		j.shown = append(j.shown, jumpTarget{kind: jumpHit, label: snippet, msg: &h.Message,
			view: view{kind: entryChannel, path: h.Message.Channel}, root: threadRoot(h.Message), terms: terms})
	}
	if len(j.shown) == 0 {
		j.note = "no messages match"
	}
	return nil
}

func (m *Model) pickHit(t jumpTarget) tea.Cmd {
	m.flash = fmt.Sprintf("found message %d", t.msg.ID)
	m.found = &found{id: t.msg.ID, terms: append(strings.Fields(t.terms), snippetMatches(t.label)...)}
	if m.opened && m.view == t.view {
		for i, it := range m.items {
			if it.msg.ID == t.root {
				m.mainCur, m.threadOpen, m.focus = i, true, PaneThread
				cmd := m.loadThread()
				m.wantReply = t.msg.ID
				return cmd
			}
		}
	}
	m.msgChips = nil
	m.wantSel, m.wantOpen, m.wantReply = t.root, true, t.msg.ID
	m.threadOpen = false
	return m.goView(t.view)
}

func (m *Model) hitRow(t jumpTarget) string {
	mu := m.pal.fg(m.pal.muted)
	text := m.pal.fg(m.pal.text)
	mark := lg.NewStyle().Foreground(m.pal.pillText).Background(m.pal.accent).Bold(true)
	row := " " + mu.Render("#"+t.msg.Channel) + " " + m.pal.fg(m.pal.bright).Bold(true).Render(shortName(t.msg.Author)) + " "
	snippet := strings.Join(strings.Fields(t.label), " ")
	for snippet != "" {
		before, rest, found := strings.Cut(snippet, bus.MatchOpen)
		row += text.Render(before)
		if !found {
			break
		}
		match, after, _ := strings.Cut(rest, bus.MatchClose)
		row += mark.Render(match)
		snippet = after
	}
	return row + " "
}

type found struct {
	id      int64
	terms   []string
	reached bool
}

func snippetMatches(snippet string) []string {
	var out []string
	for {
		_, rest, ok := strings.Cut(snippet, bus.MatchOpen)
		if !ok {
			return out
		}
		match, after, _ := strings.Cut(rest, bus.MatchClose)
		out = append(out, match)
		snippet = after
	}
}

func (m *Model) settleFound() {
	switch {
	case m.found == nil:
	case m.selectedID() == m.found.id:
		m.found.reached = true
	case m.found.reached:
		m.found = nil
	}
}

func (m *Model) foundIn(msg bus.Message) []string {
	if m.found == nil || m.found.id != msg.ID {
		return nil
	}
	return m.found.terms
}

func (m *Model) markFound(msg bus.Message, text string, base lg.Style) string {
	terms := m.foundIn(msg)
	if len(terms) == 0 {
		return base.Render(text)
	}
	mark := lg.NewStyle().Foreground(m.pal.pillText).Background(m.pal.accent).Bold(true)
	var b strings.Builder
	plain := 0
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		if !isWordRune(r) || i > 0 && isWordRune(lastRune(text[:i])) {
			i += n
			continue
		}
		end := i
		for end < len(text) {
			r, n := utf8.DecodeRuneInString(text[end:])
			if !isWordRune(r) {
				break
			}
			end += n
		}
		if matchesTerm(text[i:end], terms) {
			b.WriteString(base.Render(text[plain:i]))
			b.WriteString(mark.Render(text[i:end]))
			plain = end
		}
		i = end
	}
	b.WriteString(base.Render(text[plain:]))
	return b.String()
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

func matchesTerm(w string, terms []string) bool {
	w = strings.ToLower(w)
	for _, t := range terms {
		if t = strings.ToLower(t); t != "" && strings.HasPrefix(w, t) {
			return true
		}
	}
	return false
}
