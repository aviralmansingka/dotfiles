package holotable

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/app/proposals"
	"mission.local/prototype/internal/domain/mission"
)

type missionNote struct {
	blank bool
	run   func(text string) tea.Cmd
}

type missionDoneMsg struct {
	done  string
	draft string
	err   error
}

func editsOf(c MissionCard) []proposals.Note {
	return slices.DeleteFunc(slices.Clone(c.Edits), func(n proposals.Note) bool { return n.Edit == nil })
}

func pendingEdits(c MissionCard) []proposals.Note {
	return slices.DeleteFunc(editsOf(c), func(n proposals.Note) bool { return n.Edit.State != proposals.Pending })
}

func (m *Model) selectedEdit(c MissionCard) (proposals.Note, int) {
	all := editsOf(c)
	if i := slices.IndexFunc(all, func(n proposals.Note) bool { return n.ID == m.msn.edit }); i >= 0 {
		return all[i], i
	}
	if len(all) == 0 {
		return proposals.Note{}, -1
	}
	i := len(all) - 1
	if waiting := pendingEdits(c); len(waiting) > 0 {
		last := waiting[len(waiting)-1].ID
		i = slices.IndexFunc(all, func(n proposals.Note) bool { return n.ID == last })
	}
	return all[i], i
}

func (m *Model) openEdits() { m.msn.edits, m.msn.edit, m.msn.scroll = true, 0, 0 }

func (m *Model) editsAct(c MissionCard, act action, delta int) tea.Cmd {
	all := editsOf(c)
	_, at := m.selectedEdit(c)
	switch act {
	case actDown, actUp, actTop, actBottom:
		if len(all) > 0 {
			m.msn.edit, m.msn.scroll = all[clampMove(at, delta, len(all))].ID, 0
		}
	case actHalfDown:
		m.msn.scroll += 10
	case actHalfUp:
		m.msn.scroll -= 10
	case actSpecEdits:
		return m.askCody(c)
	case actAnswer:
		return m.answerSelectedEdit(c)
	}
	return nil
}

func (m *Model) askCody(c MissionCard) tea.Cmd {
	ctx, src, handle, actor := m.ctx, m.msn.src, c.Handle, m.actor
	return m.askMission("ask cody · ", "what to change in this mission", false, func(text string) tea.Cmd {
		return m.runMission("asked Cody", func() error { return src.AskEdit(ctx, handle, text, actor) })
	})
}

func (m *Model) answerSelectedEdit(c MissionCard) tea.Cmd {
	n, _ := m.selectedEdit(c)
	if n.Edit == nil || n.Edit.State != proposals.Pending && n.Edit.State != proposals.Outdated {
		return m.answerEdit(c, n, true)
	}
	var items []sheetItem
	if n.Edit.State == proposals.Pending {
		items = append(items, sheetItem{"a", "Accept", func() tea.Cmd { return m.answerEdit(c, n, true) }})
	}
	return m.choose(editName(n.Edit), append(items, sheetItem{"r", "Send back…", func() tea.Cmd { return m.answerEdit(c, n, false) }})...)
}

func (m *Model) answerEdit(c MissionCard, n proposals.Note, accept bool) tea.Cmd {
	if n.Edit == nil {
		m.flash = "there is no edit to answer; e asks Cody for one"
		return nil
	}
	name := editName(n.Edit)
	open := n.Edit.State == proposals.Pending || !accept && n.Edit.State == proposals.Outdated
	switch {
	case n.Edit.State == proposals.Outdated && accept:
		m.flash = name + " was written for an older spec; send it back so Cody rebases it"
		return nil
	case !open:
		m.flash = name + " is already " + string(n.Edit.State)
		return nil
	case mission.Allow(actingProfile(m.actor), "accept") != nil:
		m.flash = m.who(m.actor) + " may not decide an edit; only the " + mission.Who("accept") + " may"
		return nil
	case m.msn.busy:
		m.flash = "still running the last key"
		return nil
	}
	ctx, src, handle, actor := m.ctx, m.msn.src, c.Handle, m.actor
	if accept {
		return m.runMission(name+" accepted", func() error { return src.AcceptEdit(ctx, handle, n.ID, actor) })
	}
	return m.askMission("send back "+name+" · ", "what Cody should change", false, func(text string) tea.Cmd {
		return m.runMission(name+" sent back to Cody", func() error { return src.SendBackEdit(ctx, handle, n.ID, text, actor) })
	})
}

func (m *Model) runMission(done string, do func() error) tea.Cmd {
	m.msn.busy, m.flash = true, "…"
	return func() tea.Msg { return missionDoneMsg{done: done, err: do()} }
}

func (m *Model) askMission(prompt, placeholder string, blank bool, run func(string) tea.Cmd) tea.Cmd {
	m.mode, m.msn.note = ModeLabel, &missionNote{blank: blank, run: run}
	m.filter.Reset()
	m.filter.Prompt, m.filter.Placeholder = prompt, placeholder
	return m.filter.Focus()
}

func (m *Model) missionNoteKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "enter":
		n, text := m.msn.note, strings.TrimSpace(m.filter.Value())
		m.msn.note = nil
		m.closeLabel()
		if msg.String() == "esc" {
			return nil
		}
		if text == "" && !n.blank {
			m.flash = "it needs a note; nothing was sent"
			return nil
		}
		return n.run(text)
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

func editName(e *proposals.Edit) string { return fmt.Sprintf("edit #%d v%d", e.Number, e.Version) }

func (m *Model) missionTabs(c MissionCard) string {
	tab := func(on bool, name string) string {
		if on {
			return m.pal.fg(m.pal.accent).Bold(true).Underline(true).Render(name)
		}
		return m.pal.fg(m.pal.muted).Render(name)
	}
	edits := "edits"
	if n := len(pendingEdits(c)); n > 0 {
		edits += fmt.Sprintf(" ●%d", n)
	}
	return tab(!m.msn.edits, "steps") + m.pal.fg(m.pal.faint).Render(" │ ") + tab(m.msn.edits, edits)
}

func (m *Model) editState(s proposals.State) string {
	switch s {
	case proposals.Pending:
		return m.pal.fg(m.pal.stateClaimed).Render("● pending")
	case proposals.Accepted:
		return m.pal.fg(m.pal.stateReady).Render("✓ accepted")
	case proposals.SentBack:
		return m.pal.fg(m.pal.alert).Render("✗ sent back")
	}
	return m.pal.fg(m.pal.muted).Render("◌ " + string(s))
}

func (m *Model) editHints(c MissionCard) string {
	sel, at := m.selectedEdit(c)
	var keys []string
	if at >= 0 {
		if sel.Edit.State == proposals.Pending || sel.Edit.State == proposals.Outdated {
			keys = append(keys, "a", "answer")
		}
		keys = append(keys, "j k", "edit")
	}
	return m.keyHints(append(keys, "e", "ask cody", "esc", "steps", "space", "more")...)
}

func (m *Model) editThread(c MissionCard, w, room int) []string {
	muted, text, bright := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.bright)
	if len(c.Edits) == 0 {
		var out []string
		for _, l := range wrapWords("No edits yet. e asks Cody to change this mission's spec; the change waits here for you to accept it or send it back.", w-2) {
			out = append(out, muted.Render(l))
		}
		return out
	}
	sel, _ := m.selectedEdit(c)
	var lines []string
	top := 0
	for _, n := range c.Edits {
		if n.ID == sel.ID {
			top = len(lines)
		}
		who := m.avatar(n.Author) + " " + bright.Render(shortName(n.Author))
		if n.Decision != nil {
			who += m.pal.fg(m.pal.decision).Render("  ◆ decision")
		}
		lines = append(lines, who+muted.Render("  "+hhmm(n.At)))
		if d := n.Decision; d != nil {
			state := proposals.SentBack
			if d.Accepted {
				state = proposals.Accepted
			}
			lines = append(lines, "  "+m.editState(state)+muted.Render(fmt.Sprintf(" edit #%d v%d", d.Number, d.Version)))
		}
		for _, p := range strings.Split(n.Text, "\n") {
			for _, l := range wrapWords(p, w-4) {
				lines = append(lines, "  "+text.Render(l))
			}
		}
		if n.Edit != nil {
			lines = append(lines, m.editLines(n.Edit, n.ID == sel.ID, w)...)
		}
		lines = append(lines, "")
	}
	lines = lines[:len(lines)-1]
	room = max(1, room)
	last := max(0, len(lines)-room)
	start := min(top, last)
	m.msn.scroll = max(-start, min(last-start, m.msn.scroll))
	start += m.msn.scroll
	return lines[start:min(len(lines), start+room)]
}

func (m *Model) editLines(e *proposals.Edit, selected bool, w int) []string {
	muted, bright := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.bright)
	lead := "  "
	if selected {
		lead = m.pal.fg(m.pal.insert).Render("▸ ")
	}
	out := []string{right(lead+bright.Bold(true).Render(editName(e))+muted.Render(" · ")+bright.Render(e.Title), m.editState(e.State), w)}
	if !selected {
		changed := 0
		for _, h := range e.Hunks {
			for _, l := range h.Lines {
				if !strings.HasPrefix(l, " ") {
					changed++
				}
			}
		}
		return append(out, muted.Render("    "+plural(len(e.Hunks), "hunk", "hunks")+" · "+plural(changed, "changed line", "changed lines")))
	}
	for _, h := range e.Hunks {
		out = append(out, "    "+muted.Render("@@ ")+bright.Render(h.Part))
		for _, l := range h.Lines {
			sign, rest := l[:1], strings.TrimPrefix(l[1:], " ")
			style := muted
			switch sign {
			case "+":
				style = m.pal.fg(m.pal.stateReady)
			case "-":
				style = m.pal.fg(m.pal.alert)
			}
			for _, part := range wrapWords(rest, w-8) {
				row := style.Render(sign + " " + part)
				if sign != " " {
					row = paint(row, w-4, m.pal.selDim)
				}
				out = append(out, "    "+row)
			}
		}
	}
	return out
}
