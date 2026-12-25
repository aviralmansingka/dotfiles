package holotable

import (
	"cmp"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/domain/mission"
)

type missionMove struct {
	key, hint string
	needs     mission.Action
	argv      []string
	flag, ask string
	blank     bool
	done      string
}

type briefReadyMsg struct {
	handle, path string
	base         []byte
	err          error
}

type briefEditedMsg struct {
	briefReadyMsg
	brief []byte
}

func (m *Model) missionMoves(c MissionCard) []missionMove {
	h := c.Handle
	var out []missionMove
	add := func(a mission.Action, mv missionMove) {
		if slices.Contains(c.Allows, a) {
			mv.needs = a
			out = append(out, mv)
		}
	}
	add("start", missionMove{key: "s", hint: "start", argv: []string{"start", h}, ask: "esc cancels", blank: true, done: h + " started"})
	add("stop", missionMove{key: "S", hint: "stop", argv: []string{"stop", h}, flag: "--note", ask: "why; enter alone stops the crew", blank: true, done: h + " stopped"})
	add("resume", missionMove{key: "u", hint: "resume", argv: []string{"resume", h}, done: h + " resumed"})
	if open, ok := m.openMission(); ok && open.Handle == h && m.msn.step < len(c.Steps) && c.Steps[m.msn.step].Retry {
		step := c.Steps[m.msn.step].ID
		out = append(out, missionMove{key: "r", hint: "retry " + step, needs: "retry", argv: []string{"retry", h, step}, flag: "--note", ask: "what to do differently", done: step + " started over"})
	}
	add("reopen", missionMove{key: "R", hint: "reopen", argv: []string{"reopen", h}, flag: "--from", ask: "enter keeps the branch; scratch cuts a new one", blank: true, done: h + " reopened"})
	add("cancel", missionMove{key: "X", hint: "cancel", argv: []string{"cancel", h}, flag: "--note", ask: "why; this ends all of " + h, done: h + " canceled"})
	return out
}

func (m *Model) nextMove(c MissionCard) (missionMove, bool) {
	moves := m.missionMoves(c)
	for _, event := range []mission.Action{"start", "resume", "retry", "reopen"} {
		if i := slices.IndexFunc(moves, func(mv missionMove) bool { return mv.needs == event }); i >= 0 {
			return moves[i], true
		}
	}
	return missionMove{}, false
}

func (m *Model) advanceMission(c MissionCard) tea.Cmd {
	mv, ok := m.nextMove(c)
	if !ok {
		m.flash = "select a mission to run"
		if c.Handle != "" {
			m.flash = "nothing to run: " + c.Handle + " is " + c.Status
		}
		return nil
	}
	return m.makeMove(c, mv)
}

func (m *Model) makeMove(c MissionCard, mv missionMove) tea.Cmd {
	switch {
	case mission.Allow(actingProfile(m.actor), mv.needs) != nil:
		m.flash = m.who(m.actor) + " may not " + mv.hint + "; only the " + mission.Who(mv.needs) + " may"
	case m.taskRunner == nil:
		m.flash = errDemoMission.Error()
	case m.msn.busy:
		m.flash = "still running the last key"
	case mv.ask == "":
		return m.runMove(mv, "")
	default:
		prompt := mv.hint + " " + cmp.Or(shortHandle(c.Handle), c.Handle) + " · "
		if mv.flag == "" {
			prompt = "enter " + mv.hint + "s " + strings.TrimPrefix(prompt, mv.hint+" ")
		}
		return m.askMission(prompt, mv.ask, mv.blank, func(text string) tea.Cmd { return m.runMove(mv, text) })
	}
	return nil
}

func shortHandle(h string) string {
	_, slug, _ := strings.Cut(h, "/")
	return slug
}

func (m *Model) runMove(mv missionMove, text string) tea.Cmd {
	if text != "" && mv.flag == "" {
		m.flash = mv.hint + " takes no note; nothing was run"
		return nil
	}
	argv := mv.argv
	if text != "" {
		argv = append(slices.Clone(argv), mv.flag, text)
	}
	r, actor := m.taskRunner, m.actor
	cmd := m.runMission(mv.done, func() error { return r.Run(actor, argv...) })
	m.flash = "mission " + strings.Join(mv.argv, " ") + "…"
	return cmd
}

func (m *Model) newMission() tea.Cmd {
	cmd := m.askMission("new mission · ", "REPO/SLUG", false, func(handle string) tea.Cmd { return m.openBrief(handle) })
	if m.msn.repo != "" {
		m.filter.SetValue(m.msn.repo + "/")
		m.filter.CursorEnd()
	}
	return cmd
}

func (m *Model) openBrief(handle string) tea.Cmd {
	if handle == "" || m.msn.src == nil {
		return nil
	}
	if mission.Allow(actingProfile(m.actor), "define") != nil {
		m.flash = m.who(m.actor) + " may not define a mission; only the " + mission.Who("define") + " may"
		return nil
	}
	ctx, src, draft := m.ctx, m.msn.src, m.msn.drafts[handle]
	return func() tea.Msg {
		out := briefReadyMsg{handle: handle, path: draft}
		if out.base, out.err = src.Brief(ctx, handle); out.err != nil || draft != "" {
			return out
		}
		f, err := os.CreateTemp("", "brief-*.md")
		if err != nil {
			out.err = err
			return out
		}
		out.path = f.Name()
		_, out.err = f.Write(out.base)
		if err := f.Close(); out.err == nil {
			out.err = err
		}
		return out
	}
}

func (m *Model) editBrief(v briefReadyMsg) tea.Cmd {
	if v.err != nil {
		m.flash = oneLineOf(v.err)
		return nil
	}
	return tea.ExecProcess(editorCommand(v.path), func(err error) tea.Msg {
		out := briefEditedMsg{briefReadyMsg: v}
		if out.brief, out.err = os.ReadFile(v.path); err != nil {
			out.err = err
		}
		return out
	})
}

func (m *Model) applyBrief(v briefEditedMsg) tea.Cmd {
	if v.err == nil && string(v.brief) == string(v.base) {
		os.Remove(v.path)
		delete(m.msn.drafts, v.handle)
		m.flash = "nothing changed in " + v.handle
		return nil
	}
	if m.msn.drafts == nil {
		m.msn.drafts = map[string]string{}
	}
	m.msn.drafts[v.handle] = v.path
	if v.err != nil {
		m.flash = "editor: " + oneLineOf(v.err) + " · draft kept"
		return nil
	}
	ctx, src := m.ctx, m.msn.src
	m.msn.busy, m.flash = true, "mission define "+v.handle+"…"
	return func() tea.Msg {
		return missionDoneMsg{done: v.handle + " defined", err: src.Define(ctx, v.handle, v.base, v.brief), draft: v.handle}
	}
}

func oneLineOf(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }
