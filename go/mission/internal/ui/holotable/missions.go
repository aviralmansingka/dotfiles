package holotable

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/app/proposals"
	"mission.local/prototype/internal/domain/mission"
)

type MissionLane string

const (
	LaneCall    MissionLane = "call"
	LaneRunning MissionLane = "running"
	LaneReady   MissionLane = "ready"
	LaneDone    MissionLane = "done"
)

var missionLanes = []MissionLane{LaneCall, LaneRunning, LaneReady, LaneDone}

type MissionCard struct {
	Handle    string
	Repo      string
	Title     string
	Goal      string
	Status    string
	Lane      MissionLane
	Ticket    string
	TicketURL string
	Captain   string
	Revision  int
	Created   time.Time
	Steps     []MissionStep
	Gates     []MissionGate
	Conflict  []MissionChange
	Target    string
	Parked    string
	Merging   string
	PullURL   string
	NextCheck time.Time
	Waiting   int
	SyncError string
	Edits     []proposals.Note
	Allows    []mission.Action
}

type MissionChange struct {
	Part    string
	Mission string
	Tracker string
}

type MissionStep struct {
	ID         string
	Title      string
	Needs      []string
	Status     string
	Harness    string
	Model      string
	Running    string
	Doing      string
	Live       bool
	Working    bool
	Frozen     string
	Judge      string
	Judged     string
	Agent      string
	Budget     int
	Acceptance string
	Checks     []MissionCheck
	Attempts   []MissionAttempt
	Retry      bool
}

type MissionCheck struct {
	Name    string
	Verdict string
}

type MissionAttempt struct {
	ID      string
	Model   string
	Agent   string
	Status  string
	Note    string
	Started time.Time
	Ended   time.Time
	Active  bool
}

type MissionGate struct {
	ID       string
	After    string
	Question string
	Status   string
}

type MissionSource interface {
	List(ctx context.Context) ([]MissionCard, error)
	Wait(ctx context.Context, after int64) (int64, error)
	SetModel(ctx context.Context, handle, step, harness, model string) error
	SetJudgeModel(ctx context.Context, handle, step, model string) error
	AskEdit(ctx context.Context, handle, text, actor string) error
	AcceptEdit(ctx context.Context, handle string, id int64, actor string) error
	SendBackEdit(ctx context.Context, handle string, id int64, feedback, actor string) error
	Brief(ctx context.Context, handle string) ([]byte, error)
	Define(ctx context.Context, handle string, base, brief []byte) error
}

func WithMissions(src MissionSource) Option { return func(m *Model) { m.msn.src = src } }

func WithMissionRepo(repo string) Option { return func(m *Model) { m.msn.repo = repo } }

func WithMissionModels(models map[string][]string) Option {
	return func(m *Model) { m.msn.models = models }
}

var (
	trooperHarnesses = []string{"pi", "claude", "codex", "agy"}
	judgeHarnesses   = []string{"pi"}
)

func (p modelPick) harnesses() []string {
	if p.judge {
		return judgeHarnesses
	}
	return trooperHarnesses
}

type missionsState struct {
	src      MissionSource
	repo     string
	all      bool
	showDone bool
	models   map[string][]string
	cards    []MissionCard
	loaded   bool
	version  int64
	seq      int
	seqDone  int
	sel      string
	open     string
	step     int
	pick     *modelPick
	edits    bool
	edit     int64
	scroll   int
	free     *int
	note     *missionNote
	busy     bool
	drafts   map[string]string
	news     map[string]missionNews
	showPast bool
	showNext bool
}

type modelPick struct {
	judge   bool
	harness int
	model   int
}

type missionsMsg struct {
	seq   int
	cards []MissionCard
	err   error
}

type missionsLiveMsg struct {
	version int64
	err     error
}

type missionsRetryMsg struct{}

type modelSetMsg struct {
	step, harness, model string
	judge                bool
	err                  error
}

func (m *Model) loadMissions() tea.Cmd {
	if m.msn.src == nil {
		return nil
	}
	m.msn.seq++
	ctx, src, seq := m.ctx, m.msn.src, m.msn.seq
	return func() tea.Msg {
		cards, err := src.List(ctx)
		return missionsMsg{seq: seq, cards: cards, err: err}
	}
}

func (m *Model) watchMissions() tea.Cmd {
	if !m.live || m.msn.src == nil {
		return nil
	}
	ctx, src, after := m.ctx, m.msn.src, m.msn.version
	return func() tea.Msg {
		v, err := src.Wait(ctx, after)
		return missionsLiveMsg{version: v, err: err}
	}
}

func (m *Model) updateMissions(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case missionsMsg:
		if v.seq < m.msn.seqDone {
			return nil, true
		}
		m.msn.seqDone = v.seq
		m.errs[srcMissions] = v.err
		if v.err == nil {
			m.noteChanges(m.msn.cards, v.cards)
			m.msn.cards, m.msn.loaded = v.cards, true
			m.liveStatuses()
			m.keepMissionSel()
			if m.jump != nil && m.jump.missions {
				m.refreshJump()
			}
			m.recard()
			m.rebuildSide()
		}
		return nil, true
	case missionsLiveMsg:
		if v.err != nil {
			if m.ctx.Err() != nil || errors.Is(v.err, context.Canceled) {
				return nil, true
			}
			m.errs[srcMissions] = v.err
			return tea.Tick(liveRetry, func(time.Time) tea.Msg { return missionsRetryMsg{} }), true
		}
		m.msn.version = max(m.msn.version, v.version)
		return tea.Batch(m.loadMissions(), m.watchMissions()), true
	case missionsRetryMsg:
		return m.watchMissions(), true
	case briefReadyMsg:
		return m.editBrief(v), true
	case briefEditedMsg:
		return m.applyBrief(v), true
	case missionDoneMsg:
		m.msn.busy, m.flash = false, v.done
		if v.err != nil {
			m.flash = oneLineOf(v.err)
			if v.draft != "" {
				m.flash += " · draft kept: open " + v.draft + " again to fix it"
			}
		} else {
			if path := m.msn.drafts[v.draft]; path != "" {
				os.Remove(path)
				delete(m.msn.drafts, v.draft)
				m.msn.sel = v.draft
			}
			m.msn.edit, m.msn.scroll = 0, 0
		}
		return tea.Batch(m.loadMissions(), m.loadTasks(), m.loadSidebar()), true
	case modelSetMsg:
		m.errs[srcMissionEdit] = v.err
		if v.err == nil {
			who, when := " runs on ", " from its next attempt"
			if v.judge {
				who, when = " is judged on ", " from its next judge turn"
			}
			m.flash = v.step + who + v.harness + " · " + cmp.Or(v.model, "its default model") + when
		}
		return m.loadMissions(), true
	}
	return nil, false
}

func (m *Model) shownMissions() []MissionCard {
	var out []MissionCard
	for _, c := range m.msn.cards {
		if m.msn.all || m.msn.repo == "" || c.Repo == m.msn.repo {
			out = append(out, c)
		}
	}
	return out
}

func (m *Model) missionsWorking() bool {
	if !m.onMissions() || !m.watching() {
		return false
	}
	working := func(c MissionCard) bool {
		if mission.MissionStatus(c.Status).AwaitsOutside() {
			return false
		}
		return slices.ContainsFunc(c.Steps, func(s MissionStep) bool { return s.Working })
	}
	if c, ok := m.openMission(); ok {
		return working(c)
	}
	return slices.ContainsFunc(m.laneCards(LaneRunning), working)
}

func (m *Model) laneCards(l MissionLane) []MissionCard {
	var out []MissionCard
	for _, c := range m.shownMissions() {
		if c.Lane == l {
			out = append(out, c)
		}
	}
	return out
}

func (m *Model) visibleLanes() []MissionLane {
	if m.msn.showDone {
		return missionLanes
	}
	return missionLanes[:len(missionLanes)-1]
}

func (m *Model) boardOrder() []MissionCard {
	var out []MissionCard
	for _, l := range m.visibleLanes() {
		out = append(out, m.laneCards(l)...)
	}
	return out
}

func (m *Model) callCount() int {
	n := 0
	for _, c := range m.shownMissions() {
		if c.Lane == LaneCall || len(pendingEdits(c)) > 0 {
			n++
		}
	}
	return n
}

func (m *Model) keepMissionSel() {
	cards := m.boardOrder()
	if len(cards) == 0 {
		m.msn.sel = ""
	} else if !slices.ContainsFunc(cards, func(c MissionCard) bool { return c.Handle == m.msn.sel }) {
		m.msn.sel = cards[0].Handle
	}
	if c, ok := m.openMission(); ok {
		m.msn.step = min(m.msn.step, max(0, len(c.Steps)-1))
	} else {
		m.msn.open, m.msn.pick = "", nil
	}
}

func (m *Model) openMission() (MissionCard, bool) {
	for _, c := range m.msn.cards {
		if c.Handle == m.msn.open && m.msn.open != "" {
			return c, true
		}
	}
	return MissionCard{}, false
}

func (m *Model) selectedCard() (MissionCard, int, int) {
	for li, l := range m.visibleLanes() {
		for ri, c := range m.laneCards(l) {
			if c.Handle == m.msn.sel {
				return c, li, ri
			}
		}
	}
	return MissionCard{}, -1, -1
}

func (m *Model) moveCard(dLane, dRow int) {
	_, li, ri := m.selectedCard()
	if li < 0 {
		m.keepMissionSel()
		return
	}
	if m.phone() && dRow != 0 {
		cards := m.boardOrder()
		i := slices.IndexFunc(cards, func(c MissionCard) bool { return c.Handle == m.msn.sel })
		m.msn.sel = cards[max(0, min(len(cards)-1, i+dRow))].Handle
		return
	}
	lanes := m.visibleLanes()
	if dRow != 0 {
		lane := m.laneCards(lanes[li])
		ri = max(0, min(len(lane)-1, ri+dRow))
		m.msn.sel = lane[ri].Handle
		return
	}
	for l := li + dLane; l >= 0 && l < len(lanes); l += dLane {
		if lane := m.laneCards(lanes[l]); len(lane) > 0 {
			m.msn.sel = lane[min(ri, len(lane)-1)].Handle
			return
		}
	}
}

func focusStep(c MissionCard) int {
	for i, s := range c.Steps {
		if s.Live {
			return i
		}
	}
	for i, s := range c.Steps {
		if s.Status != "passed" {
			return i
		}
	}
	return 0
}

func (m *Model) modelOptions(harness string) []string {
	seen := map[string]bool{"": true}
	out := []string{""}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range m.msn.models[harness] {
		add(s)
	}
	for _, c := range m.msn.cards {
		for _, st := range c.Steps {
			if harness == judgeHarnesses[0] {
				add(st.Judge)
			}
			if st.Harness != harness {
				continue
			}
			add(st.Model)
			for _, a := range st.Attempts {
				add(a.Model)
			}
		}
	}
	return out
}

func (m *Model) startPick() {
	c, ok := m.openMission()
	if !ok || len(c.Steps) == 0 {
		return
	}
	st := c.Steps[m.msn.step]
	switch {
	case st.Frozen == "":
		m.msn.pick = m.pickFor(st, false)
	case st.Judged == "":
		m.msn.pick = m.pickFor(st, true)
	default:
		m.flash = st.ID + " keeps its model: " + st.Frozen
	}
}

func (m *Model) pickFor(st MissionStep, judge bool) *modelPick {
	p := &modelPick{judge: judge}
	model := st.Judge
	if !judge {
		p.harness, model = max(0, slices.Index(trooperHarnesses, st.Harness)), st.Model
	}
	p.model = max(0, slices.Index(m.modelOptions(p.harnesses()[p.harness]), model))
	return p
}

func (m *Model) switchPick(st MissionStep) {
	judge := !m.msn.pick.judge
	switch {
	case !judge && st.Frozen != "":
		m.flash = st.ID + " keeps its model: " + st.Frozen
	case judge && st.Judged != "":
		m.flash = st.ID + " keeps its judge: " + st.Judged
	default:
		m.msn.pick = m.pickFor(st, judge)
	}
}

func (m *Model) savePick() tea.Cmd {
	c, ok := m.openMission()
	p := m.msn.pick
	m.msn.pick = nil
	if !ok || p == nil || m.msn.src == nil {
		return nil
	}
	step := c.Steps[m.msn.step].ID
	harness := p.harnesses()[p.harness]
	model := m.modelOptions(harness)[p.model]
	ctx, src, handle := m.ctx, m.msn.src, c.Handle
	return func() tea.Msg {
		if p.judge {
			return modelSetMsg{step: step, harness: harness, model: model, judge: true, err: src.SetJudgeModel(ctx, handle, step, model)}
		}
		return modelSetMsg{step: step, harness: harness, model: model, err: src.SetModel(ctx, handle, step, harness, model)}
	}
}

func (m *Model) missionTargets() []jumpTarget {
	targets := make([]jumpTarget, len(m.msn.cards))
	for i := range m.msn.cards {
		c := &m.msn.cards[i]
		targets[i] = jumpTarget{kind: jumpMission, label: strings.TrimSpace(c.Ticket + " " + c.Title), card: c}
	}
	return targets
}

func (m *Model) startMissionJump() tea.Cmd {
	m.mode, m.jump = ModeJump, &jumpList{missions: true}
	m.filter.Reset()
	m.filter.Prompt = "⌕ "
	m.filter.Placeholder = "find mission by ticket or title"
	m.refreshJump()
	return m.filter.Focus()
}

func (m *Model) modelKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.msn.pick
	opts := m.modelOptions(p.harnesses()[p.harness])
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "j", "down":
		p.model = min(len(opts)-1, p.model+1)
	case "k", "up":
		p.model = max(0, p.model-1)
	case "h", "left":
		p.harness, p.model = max(0, p.harness-1), 0
	case "l", "right":
		p.harness, p.model = min(len(p.harnesses())-1, p.harness+1), 0
	case "tab", "shift+tab":
		if c, ok := m.openMission(); ok {
			m.switchPick(c.Steps[m.msn.step])
		}
	case "enter":
		return m.savePick()
	case "esc":
		m.msn.pick = nil
	}
	return nil
}

const missionJump = 5

func (m *Model) missionAct(act action) tea.Cmd {
	m.msn.free = nil
	delta, moves := map[action]int{actDown: 1, actUp: -1, actHalfDown: missionJump, actHalfUp: -missionJump, actTop: -1 << 30, actBottom: 1 << 30}[act]
	c, opened := m.openMission()
	switch {
	case opened && m.msn.edits:
		return m.editsAct(c, act, delta)
	case moves && opened:
		m.msn.step = clampMove(m.msn.step, delta, len(c.Steps))
		return nil
	case moves:
		m.moveCard(0, delta)
		return nil
	case !opened:
		c, _, _ = m.selectedCard()
	}
	switch act {
	case actAdvance:
		return m.advanceMission(c)
	case actLeft:
		m.moveCard(-1, 0)
	case actRight:
		m.moveCard(1, 0)
	case actOpen:
		if !opened && c.Handle != "" {
			m.openCard(c)
		}
	case actNew:
		return m.newMission()
	case actToggleDone:
		m.toggleDone()
	case actModel:
		m.startPick()
	case actSpecEdits:
		m.openEdits()
	case actAnswer:
		return m.answerMission()
	case actOpenAgent:
		if opened && !m.msn.edits {
			return m.startOpenStepAgent()
		}
	case actOpenChat:
		return m.openChat(c)
	}
	return nil
}

func (m *Model) openChat(c MissionCard) tea.Cmd {
	if c.Handle == "" {
		m.flash = "no mission selected"
		return nil
	}
	return m.goView(view{kind: entryChannel, path: "m/" + c.Handle})
}
