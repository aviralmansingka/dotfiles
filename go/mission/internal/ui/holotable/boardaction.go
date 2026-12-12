package holotable

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"mission.local/prototype/internal/domain/mission"
)

type Runner interface {
	Run(ctx context.Context, actor string, args ...string) (string, error)
}

func WithRunner(r Runner) Option { return func(m *Model) { m.runner = r } }

type boardActions struct {
	runner          Runner
	pager           func(*exec.Cmd, tea.ExecCallback) tea.Cmd
	prompt          action
	target          string
	command, result string
	busy            bool
}

type boardResultMsg struct{ actor, text string }
type pagerDoneMsg struct{ err error }

func (m *Model) openLog() tea.Cmd {
	path := m.detail.logs[m.detail.off]
	if path == "" {
		return nil
	}
	pager := cmp.Or(os.Getenv("PAGER"), "less")
	cmd := exec.CommandContext(m.ctx, "sh", "-c", pager+` "$1"`, "holotable-pager", path)
	return m.pager(cmd, func(err error) tea.Msg { return pagerDoneMsg{err} })
}

var boardPermission = map[action]mission.Action{
	actRestart: "retry", actReview: "accept", actRetry: "reopen", actStop: "stop", actResume: "resume",
}

func (m *Model) allowed(act action) bool {
	permission, ok := boardPermission[act]
	if !ok && act != actOpenActor {
		return true
	}
	_, role, _, _ := RoleBadge(m.actor)
	if act == actOpenActor {
		return role == RoleHuman || role == RoleCommander
	}
	_, profile, _ := strings.Cut(m.actor, "/")
	if role == RoleCommander {
		profile = "commander"
	}
	return role != RoleUnknown && mission.Allow(profile, permission) == nil
}

func (m *Model) boardAction(act action) tea.Cmd {
	if m.runner == nil || !m.allowed(act) || m.busy {
		return nil
	}
	step, ok := m.linkStep()
	if !ok {
		return nil
	}
	handle, id, _ := cutLast(step.ID, "/")
	switch act {
	case actOpenActor:
		return m.runMission("open", handle, id)
	case actStop:
		return m.runMission("stop", handle)
	case actResume:
		return m.runMission("resume", handle)
	case actReview:
		m.filter.Prompt, m.filter.Placeholder = "accept: ", "note (enter confirms, esc cancels)"
	case actRetry:
		m.filter.Prompt, m.filter.Placeholder = "reopen from: ", "current or scratch"
	case actRestart:
		m.filter.Prompt, m.filter.Placeholder = "restart: ", "note"
	}
	m.command, m.prompt, m.target = "", act, step.ID
	m.filter.Reset()
	return m.filter.Focus()
}

func (m *Model) boardPromptKey(msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case key.Matches(msg, binding(actQuit).Binding):
		return tea.Quit
	case key.Matches(msg, binding(actEscape).Binding):
		m.endPrompt()
		return nil
	case msg.Code == tea.KeyEnter:
		handle, step, _ := cutLast(m.target, "/")
		value := strings.TrimSpace(m.filter.Value())
		var args []string
		switch m.prompt {
		case actReview:
			if value != "" {
				args = []string{"accept", handle, "--note", value}
			}
		case actRetry:
			switch value {
			case "current":
				args = []string{"reopen", handle}
			case "scratch":
				args = []string{"reopen", handle, "--from", "scratch"}
			}
		case actRestart:
			if value != "" {
				args = []string{"retry", handle, step, "--note", value}
			}
		}
		if args == nil {
			m.flash = "enter " + m.filter.Placeholder
			return nil
		}
		m.endPrompt()
		return m.runMission(args...)
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

func (m *Model) endPrompt() {
	m.filter.Blur()
	m.filter.Prompt = "/ "
	m.prompt = actNone
}

func (m *Model) runMission(args ...string) tea.Cmd {
	m.command, m.result, m.busy = "mission "+strings.Join(args, " "), "running…", true
	ctx, actor, r := m.ctx, m.actor, m.runner
	return func() tea.Msg {
		out, err := r.Run(ctx, actor, args...)
		out = strings.Join(strings.Fields(ansi.Strip(out)), " ")
		if err != nil {
			out = strings.TrimSpace(errorText(err) + " " + out)
		}
		return boardResultMsg{actor, cmp.Or(out, "OK")}
	}
}
