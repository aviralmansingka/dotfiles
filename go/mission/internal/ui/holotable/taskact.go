package holotable

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/domain/mission"
)

type TaskRunner interface {
	Run(actor string, argv ...string) error
}

func WithTaskRunner(r TaskRunner) Option { return func(m *Model) { m.taskRunner = r } }

type taskMove struct {
	act     action
	needs   mission.Action
	on      bool
	label   string
	argv    []string
	flag    string
	ask     string
	blank   bool
	done    string
	primary bool
	danger  bool
}

type taskDoneMsg struct {
	done string
	err  error
}

func taskMoves(t Task, actor string, now time.Time) []taskMove {
	cur, profile := stateNow(t, now), actingProfile(actor)
	handle, _, _ := cutLast(t.ID, "/")
	allows := func(a mission.Action) bool { return slices.Contains(t.Allows, a) }
	held := t.Run != ""
	report := func(status mission.ProgressStatus, summary ...string) []string {
		argv := []string{"progress", handle, "--attempt", t.Run, "--actor", profile, "--status", string(status), "--event-id", "holotable-" + strconv.FormatInt(now.UnixNano(), 10)}
		return append(argv, summary...)
	}

	unblock := taskMove{act: actUnblock, primary: true}
	switch {
	case t.Checkpoint != "" && allows("accept"):
		unblock.needs, unblock.on, unblock.label = "accept", true, "accept "+t.Checkpoint+"…"
		unblock.argv, unblock.flag = []string{"accept", handle, t.Checkpoint}, "--note"
		unblock.ask, unblock.done = "what you checked", t.Checkpoint+" accepted"
	case allows("resume"):
		unblock.needs, unblock.on, unblock.label = "resume", true, "resume the crew"
		unblock.argv, unblock.done = []string{"resume", handle}, handle+" resumed"
	default:
		unblock.needs, unblock.label = "claim", "unblock…"
		unblock.on = held && cur == TaskBlocked && t.Blocked != nil && t.Blocked.Kind != "stopped"
		unblock.argv, unblock.flag = report(mission.ProgressWorking), "--summary"
		unblock.ask, unblock.done = "what unblocked it", t.Step+" unblocked"
	}

	again := taskMove{act: actReopen, needs: "retry", on: allows("retry") && cur != TaskClaimed && (cur != TaskBlocked || t.Checkpoint != ""), label: "retry the step…",
		argv: []string{"retry", handle, t.Step}, flag: "--note", ask: "what to do differently", done: t.Step + " started over", primary: cur != TaskBlocked}
	if t.Checkpoint != "" {
		again.label = "send " + t.Checkpoint + " back…"
	}
	if allows("reopen") {
		again = taskMove{act: actReopen, needs: "reopen", on: cur == TaskFailed || cur == TaskCanceled, label: "reopen the mission…",
			argv: []string{"reopen", handle}, flag: "--from", ask: "enter keeps the branch; scratch cuts a new one", blank: true, done: handle + " reopened", primary: true}
	}

	return []taskMove{
		{act: actClaim, needs: "claim", on: cur == TaskReady && allows("claim") && (t.For == "" || shortName(t.For) == profile), label: "claim",
			argv: []string{"claim", handle, t.Step, "--agent", profile}, done: t.Step + " claimed", primary: true},
		unblock,
		again,
		{act: actRenew, needs: "claim", on: held && t.State == TaskClaimed && t.Claim != nil && shortName(t.Claim.Actor) == profile, label: "renew the lease",
			argv: []string{"heartbeat", handle, "--attempt", t.Run}, done: t.Step + " lease renewed"},
		{act: actBlock, needs: "claim", on: held && cur == TaskClaimed, label: "block for a person…",
			argv: report(mission.ProgressNeedsInput, "--summary", "Blocked for a person"), flag: "--blocker", ask: "what a person must decide", done: t.Step + " blocked"},
		{act: actRelease, needs: "claim", on: held, label: "release the claim…",
			argv: []string{"release", handle, t.Step, "--attempt", t.Run}, flag: "--note", ask: "why; enter alone releases it", blank: true, done: t.Step + " released"},
		{act: actCancel, needs: "cancel", on: allows("cancel") && cur != TaskCompleted && cur != TaskCanceled, label: "cancel the mission…",
			argv: []string{"cancel", handle}, flag: "--note", ask: "why; this ends all of " + handle, done: handle + " canceled", danger: true},
	}
}

func (m *Model) offered(t Task) []taskMove {
	var out []taskMove
	for _, mv := range taskMoves(t, m.actor, m.at) {
		if mv.on && mission.Allow(actingProfile(m.actor), mv.needs) == nil {
			out = append(out, mv)
		}
	}
	return out
}

func (m *Model) taskAction(act action) tea.Cmd {
	if m.view.kind != entryTasks {
		return nil
	}
	if !m.threadOpen || !m.detail.loaded {
		m.flash = "open the step with enter; its card lists the keys that work on it"
		return nil
	}
	if m.taskBusy {
		m.flash = "still running the last key"
		return nil
	}
	t := m.detail.task
	moves := taskMoves(t, m.actor, m.at)
	mv := moves[slices.IndexFunc(moves, func(mv taskMove) bool { return mv.act == act })]
	switch {
	case !mv.on:
		m.flash = binding(act).Help().Key + " does nothing here: " + t.Step + " is " + string(stateNow(t, m.at))
		return nil
	case mission.Allow(actingProfile(m.actor), mv.needs) != nil:
		m.flash = m.who(m.actor) + " may not " + strings.TrimSuffix(mv.label, "…") + "; only the " + mission.Who(mv.needs) + " may"
		return nil
	case m.taskRunner == nil:
		m.flash = "demo steps take no mission commands"
		return nil
	case mv.flag == "":
		return m.runTask(mv)
	}
	m.mode, m.acting = ModeLabel, &mv
	m.filter.Reset()
	m.filter.Prompt = strings.TrimSuffix(mv.label, "…") + " · "
	m.filter.Placeholder = mv.ask
	return m.filter.Focus()
}

func (m *Model) taskNoteKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "enter":
		mv, note := *m.acting, strings.TrimSpace(m.filter.Value())
		m.acting = nil
		m.closeLabel()
		switch {
		case msg.String() == "esc":
			return nil
		case note != "":
			mv.argv = append(slices.Clone(mv.argv), mv.flag, note)
		case !mv.blank:
			m.flash = "it needs a note; nothing was run"
			return nil
		}
		return m.runTask(mv)
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

func (m *Model) runTask(mv taskMove) tea.Cmd {
	m.taskBusy = true
	m.flash = "mission " + strings.Join(mv.argv[:2], " ") + "…"
	r, actor := m.taskRunner, m.actor
	return func() tea.Msg { return taskDoneMsg{mv.done, r.Run(actor, mv.argv...)} }
}

func (m *Model) applyTaskDone(v taskDoneMsg) tea.Cmd {
	m.taskBusy = false
	m.flash = v.done
	if v.err != nil {
		m.flash = strings.Join(strings.Fields(v.err.Error()), " ")
	}
	return tea.Batch(m.loadTasks(), m.readDetail(), m.loadSidebar())
}
