package holotable

import (
	"fmt"
	"image/color"
	"math"
	"os"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

type RunRequest struct {
	Message int64
	Thread  int64
	Channel string
	Author  string
	Cwd     string
	Scripts []string
}

type CommandRunner interface {
	Workdir(msg bus.Message) (string, error)
	Run(req RunRequest) (string, error)
}

func WithCommandRunner(r CommandRunner) Option { return func(m *Model) { m.commands = r } }

type runRow struct {
	shellCommand
	checked bool
}

type runPick struct {
	msg     bus.Message
	agent   bool
	rows    []runRow
	cur     int
	cwd     string
	confirm []string
	editing int
	input   *textinput.Model
	note    string
}

const (
	editingCwd  = -1
	runPickHead = 2
)

type commandsRanMsg struct {
	result string
	err    error
}

func (r runRow) runnable() bool { return r.placeholder == "" }

func (m *Model) startRun() tea.Cmd {
	msg, ok := m.selectedMsg()
	if !ok {
		m.flash = "select a message with shell commands to run"
		return nil
	}
	cmds := shellCommands(msg.Text)
	if len(cmds) == 0 {
		m.flash = "no shell commands in this message"
		return nil
	}
	_, role, _, _ := RoleBadge(msg.Author)
	p := &runPick{msg: msg, agent: msg.Author != m.actor && role != RoleHuman}
	p.cwd, p.note = m.runCwd(msg)
	for _, c := range cmds {
		p.rows = append(p.rows, runRow{shellCommand: c, checked: c.placeholder == "" && !c.untagged})
	}
	if len(p.rows) == 1 && msg.Author == m.actor && p.rows[0].checked && p.rows[0].danger == "" && m.commands != nil {
		return m.launchRun(p, []string{p.rows[0].script})
	}
	m.runPick = p
	return nil
}

func (m *Model) runCwd(msg bus.Message) (dir, note string) {
	if m.commands != nil {
		dir, err := m.commands.Workdir(msg)
		if err != nil {
			note = err.Error()
		}
		if dir != "" {
			return dir, note
		}
	}
	dir, _ = os.Getwd()
	return dir, note
}

func (p *runPick) checkedScripts() []string {
	var out []string
	for _, r := range p.rows {
		if r.checked && r.runnable() {
			out = append(out, r.script)
		}
	}
	return out
}

func (p *runPick) allScripts() (scripts, flagged []string) {
	for _, r := range p.rows {
		if r.runnable() && (!r.untagged || r.checked) {
			scripts = append(scripts, r.script)
			if r.danger != "" {
				flagged = append(flagged, r.script)
			}
		}
	}
	return scripts, flagged
}

func (m *Model) runPickKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.runPick
	if p.input != nil {
		return m.runEditKey(msg)
	}
	k := msg.String()
	if p.confirm != nil {
		scripts := p.confirm
		p.confirm = nil
		if k == "y" {
			return m.launchRun(p, scripts)
		}
		return nil
	}
	p.note = ""
	switch k {
	case "j", "down":
		p.cur = min(p.cur+1, len(p.rows)-1)
	case "k", "up":
		p.cur = max(p.cur-1, 0)
	case "space", "x":
		r := &p.rows[p.cur]
		if !r.runnable() {
			p.note = "edit " + r.placeholder + " first: i"
			return nil
		}
		r.checked = !r.checked
	case "a", "n":
		for i := range p.rows {
			p.rows[i].checked = k == "a" && p.rows[i].runnable()
		}
	case "i":
		m.startRunEdit(p.cur, p.rows[p.cur].script)
	case "c":
		m.startRunEdit(editingCwd, p.cwd)
	case "y":
		scripts := p.checkedScripts()
		if len(scripts) == 0 {
			p.note = "nothing checked to yank"
			return nil
		}
		m.runPick = nil
		return m.clip(strings.Join(scripts, "\n"))
	case "enter":
		scripts := p.checkedScripts()
		if len(scripts) == 0 {
			p.note = "nothing runnable is checked: space checks a row, i edits a placeholder"
			return nil
		}
		return m.launchRun(p, scripts)
	case "A":
		scripts, flagged := p.allScripts()
		if len(scripts) == 0 {
			p.note = "no row can run yet: i edits a placeholder"
			return nil
		}
		if p.agent && len(flagged) > 0 {
			p.confirm = scripts
			return nil
		}
		return m.launchRun(p, scripts)
	case "esc", "q":
		m.runPick = nil
	}
	return nil
}

func (m *Model) startRunEdit(row int, value string) {
	in := textinput.New()
	in.SetStyles(m.filter.Styles())
	in.Prompt = ""
	in.SetValue(strings.ReplaceAll(value, "\n", "; "))
	if row == editingCwd {
		in.SetValue(value)
	}
	in.SetWidth(max(10, m.runPickW()-8))
	in.Focus()
	in.CursorEnd()
	m.runPick.input, m.runPick.editing = &in, row
}

func (m *Model) runEditKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.runPick
	switch msg.String() {
	case "esc":
		p.input = nil
		return nil
	case "enter":
		v := strings.TrimSpace(p.input.Value())
		p.input = nil
		if v == "" {
			return nil
		}
		if p.editing == editingCwd {
			p.cwd = expandHome(v)
			return nil
		}
		r := &p.rows[p.editing]
		r.shellCommand = classify(shellCommand{script: v, untagged: r.untagged})
		r.checked = r.runnable()
		return nil
	}
	in, cmd := p.input.Update(msg)
	p.input = &in
	return cmd
}

func (m *Model) launchRun(p *runPick, scripts []string) tea.Cmd {
	if m.commands == nil {
		p.note = "runs need Rex; y copies them instead"
		return nil
	}
	m.runPick = nil
	thread := p.msg.Re
	if thread == 0 {
		thread = p.msg.ID
	}
	req := RunRequest{Message: p.msg.ID, Thread: thread, Channel: p.msg.Channel, Author: p.msg.Author, Cwd: p.cwd, Scripts: scripts}
	runner := m.commands
	m.flash = fmt.Sprintf("running %d from #%d…", len(scripts), p.msg.ID)
	return func() tea.Msg {
		result, err := runner.Run(req)
		return commandsRanMsg{result: result, err: err}
	}
}

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p == home {
			return "~"
		}
		if rest, ok := strings.CutPrefix(p, home+"/"); ok {
			return "~/" + rest
		}
	}
	return p
}

func (m *Model) runPickW() int {
	widest := 0
	for _, r := range m.runPick.rows {
		for _, line := range strings.Split(r.script, "\n") {
			widest = max(widest, lg.Width(line))
		}
	}
	_, flagged := m.runPick.allScripts()
	confirm := lg.Width(fmt.Sprintf("A runs %d flagged from an agent: %s · y runs all, any other key backs out", len(flagged), strings.Join(flagged, " · ")))
	return min(m.width-2, max(lg.Width(m.hintRows(math.MaxInt, false, " · ", m.runPickHints()...)[0]), confirm, widest+40)+4)
}

func (m *Model) runPickBox() string {
	p := m.runPick
	w := m.runPickW()
	in := w - 4
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	_, role, _, _ := RoleBadge(p.msg.Author)
	who := m.pal.fg(m.roleColor(p.msg.Author, role)).Bold(true).Render(p.msg.Author)
	if p.agent {
		who += muted.Render(" (agent)")
	}
	body := []string{
		muted.Render("from ") + m.pal.fg(m.pal.link).Render(fmt.Sprintf("#%d", p.msg.ID)) + muted.Render(" by ") + who +
			muted.Render(" · runs in ") + text.Render(tildePath(p.cwd)),
		"",
	}
	for i, r := range p.rows {
		body = append(body, m.runPickRow(i, r, in))
	}
	body = append(body, "", m.runPickStatus(in), "")
	body = append(body, m.hintRows(in, false, " · ", m.runPickHints()...)...)
	return m.box(w, len(body)+2, "Run commands", strings.Join(body, "\n"), true)
}

func (m *Model) runPickRow(i int, r runRow, w int) string {
	p := m.runPick
	base := lg.NewStyle()
	if i == p.cur {
		base = base.Background(m.pal.selBg)
	}
	fg := func(c color.Color) lg.Style { return base.Foreground(c) }
	cursor, mark := "  ", "[ ]"
	if i == p.cur {
		cursor = "▸ "
	}
	markInk := m.pal.muted
	if r.checked {
		mark, markInk = "[x]", m.pal.accent
	}
	lines := strings.Split(r.script, "\n")
	script := lines[0]
	if len(lines) > 1 {
		script += fmt.Sprintf("  +%d lines", len(lines)-1)
	}
	left := fg(m.pal.insert).Render(cursor) + fg(markInk).Render(mark) + fg(m.pal.muted).Render(fmt.Sprintf(" %d  ", i+1))
	tag := ""
	switch {
	case r.placeholder != "":
		tag = fg(m.pal.warn).Render("⚠ placeholder " + r.placeholder + " · i edits")
	case r.danger != "":
		tag = fg(m.pal.warn).Render("⚠ " + r.danger)
	case r.untagged:
		tag = fg(m.pal.muted).Render("? untagged fence")
	}
	room := max(4, w-lg.Width(left)-lg.Width(tag)-2)
	mid := fg(m.pal.text).Render(ansi.Truncate(script, room, "…"))
	gap := max(1, w-lg.Width(left)-lg.Width(mid)-lg.Width(tag))
	return left + mid + base.Render(strings.Repeat(" ", gap)) + tag
}

func (m *Model) runPickStatus(w int) string {
	p := m.runPick
	muted := m.pal.fg(m.pal.muted)
	switch {
	case p.input != nil && p.editing == editingCwd:
		return m.pal.fg(m.pal.insert).Render("cwd ") + p.input.View()
	case p.input != nil:
		return m.pal.fg(m.pal.insert).Render(fmt.Sprintf("%d ", p.editing+1)) + p.input.View()
	case p.confirm != nil:
		_, flagged := p.allScripts()
		head := m.pal.fg(m.pal.warn).Bold(true).Render(fmt.Sprintf("A runs %d flagged from an agent: ", len(flagged)))
		tail := muted.Render(" · y runs all, any other key backs out")
		room := max(4, w-lg.Width(head)-lg.Width(tail))
		return head + m.pal.fg(m.pal.text).Render(ansi.Truncate(strings.Join(flagged, " · "), room, "…")) + tail
	case p.note != "":
		return m.pal.fg(m.pal.alert).Render(p.note)
	}
	blocked := 0
	for _, r := range p.rows {
		if !r.runnable() {
			blocked++
		}
	}
	if blocked > 0 {
		if blocked == 1 {
			return muted.Render("1 row has a placeholder to edit before it can run; A skips it")
		}
		return muted.Render(fmt.Sprintf("%d rows have placeholders to edit before they can run; A skips them", blocked))
	}
	return ""
}

func (m *Model) runPickHints() []string {
	p := m.runPick
	switch {
	case p.input != nil:
		return []string{"enter", "save", "esc", "cancel"}
	case p.confirm != nil && m.drawer():
		return []string{"y", "run all", "esc", "back out"}
	}
	hints := []string{"enter", fmt.Sprintf("run %d", len(p.checkedScripts())), "space", "toggle", "q", "close"}
	return append(append(hints, m.allNoneHints()...), "i", "edit", "c", "cwd", "y", "yank", "A", "run all")
}
