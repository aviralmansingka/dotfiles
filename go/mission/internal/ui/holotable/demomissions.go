package holotable

import (
	"context"
	"slices"
	"sync"
	"time"
)

type DemoMissions struct {
	mu      sync.Mutex
	cards   []MissionCard
	version int64
	changed chan struct{}
}

func NewDemoMissions(now time.Time) *DemoMissions {
	return &DemoMissions{cards: demoMissionCards(now), version: 1, changed: make(chan struct{})}
}

func (d *DemoMissions) List(ctx context.Context) ([]MissionCard, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]MissionCard, 0, len(d.cards))
	for _, c := range d.cards {
		c.Steps = slices.Clone(c.Steps)
		out = append(out, c)
	}
	return out, nil
}

func (d *DemoMissions) Wait(ctx context.Context, after int64) (int64, error) {
	for {
		d.mu.Lock()
		v, ch := d.version, d.changed
		d.mu.Unlock()
		if v > after {
			return v, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-ch:
		}
	}
}

func (d *DemoMissions) SetModel(_ context.Context, handle, step, harness, model string) error {
	return d.edit(handle, step, func(s *MissionStep) { s.Harness, s.Model = harness, model })
}

func (d *DemoMissions) SetJudgeModel(_ context.Context, handle, step, model string) error {
	return d.edit(handle, step, func(s *MissionStep) { s.Judge = model })
}

func (d *DemoMissions) edit(handle, step string, change func(*MissionStep)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for ci := range d.cards {
		if d.cards[ci].Handle != handle {
			continue
		}
		c := &d.cards[ci]
		c.Steps = slices.Clone(c.Steps)
		for si := range c.Steps {
			if c.Steps[si].ID == step {
				change(&c.Steps[si])
				c.Revision++
				d.version++
				close(d.changed)
				d.changed = make(chan struct{})
				return nil
			}
		}
	}
	return nil
}

func demoMissionCards(now time.Time) []MissionCard {
	at := func(d time.Duration) time.Time { return now.Add(-d) }
	passed := func(id, title, harness, model string, checks ...string) MissionStep {
		s := MissionStep{ID: id, Title: title, Status: "passed", Harness: harness, Model: model, Budget: 3, Frozen: "it is merged and frozen", Judged: "it is merged and frozen",
			Attempts: []MissionAttempt{{ID: "run-1", Model: model, Status: "succeeded", Started: at(3 * time.Hour)}}}
		s.Checks = []MissionCheck{{Name: "nonempty-artifact", Verdict: "passed"}}
		for _, c := range checks {
			s.Checks = append(s.Checks, MissionCheck{Name: c, Verdict: "passed"})
		}
		return s
	}
	waiting := func(id, title, harness, model string, checks ...string) MissionStep {
		s := MissionStep{ID: id, Title: title, Status: "pending", Harness: harness, Model: model, Budget: 3, Checks: []MissionCheck{{Name: "nonempty-artifact"}}}
		for _, c := range checks {
			s.Checks = append(s.Checks, MissionCheck{Name: c})
		}
		return s
	}
	awaiting := func(s MissionStep) MissionStep {
		s.Frozen, s.Judged = "it passed; a new model would rerun it, so reopen it first", ""
		return s
	}
	after := func(s MissionStep, needs ...string) MissionStep {
		s.Needs = append([]string{}, needs...)
		return s
	}
	return []MissionCard{
		{
			Handle: "dotfiles/tracker-sync", Repo: demoRepo, Title: "Tracker edits flow back to the bus", Lane: LaneRunning, Status: "running",
			Goal:   "A person edits a mission's issue or sub-issues in GitHub, and the bus picks up the new spec within a minute. An edit the domain refuses is reverted on the issue with a comment saying why.",
			Ticket: "#912", Captain: "captain-tracker-sync", Revision: 14, Created: at(2 * time.Hour),
			Steps: []MissionStep{
				passed("S01", "Poll issue and sub-issue updated_at", "codex", "gpt-5-codex", "cmd: go test ./internal/adapters/githubsync/..."),
				passed("S02", "Diff the fetched spec against the cache", "codex", "gpt-5-codex", "cmd: go test ./internal/app/trackersync/..."),
				{ID: "S03", Title: "Apply the edit through Redefine", Status: "running", Live: true, Harness: "claude", Model: "claude-opus-5-5",
					Running: "claude-sonnet-5-5", Agent: "trooper-tracker-sync-4", Budget: 3,
					Acceptance: "A step edit lands on the bus; an edit to a running step is refused and reverted.",
					Checks:     []MissionCheck{{Name: "nonempty-artifact", Verdict: "passed"}, {Name: "cmd: go test ./internal/app/trackersync/...", Verdict: "failed"}, {Name: "cmd: go test -run Redefine ./internal/domain/...", Verdict: "passed"}},
					Attempts: []MissionAttempt{
						{ID: "run-3", Model: "claude-sonnet-5-5", Agent: "trooper-tracker-sync-4", Status: "failed", Note: "TestConflict", Started: at(55 * time.Minute)},
						{ID: "run-4", Model: "claude-sonnet-5-5", Agent: "trooper-tracker-sync-4", Status: "running", Started: at(12 * time.Minute), Active: true},
					}},
				waiting("S04", "Revert refused edits with a comment", "codex", "gpt-5-codex", "cmd: go test ./internal/adapters/github/..."),
				waiting("S05", "Drive tape: edit an issue, see the bus", "pi", "claude-haiku-5-5", "cmd: scripts/holo-drive tapes/drive/tracker-edit.drive"),
			},
			Gates: []MissionGate{{ID: "C01", After: "S02", Question: "Is the diff granular enough to apply per step?", Status: "accepted"},
				{ID: "C02", After: "S04", Question: "Does the revert comment read well on a real issue?", Status: "not_reached"}},
		},
		{
			Handle: "dotfiles/judge-panel", Repo: demoRepo, Title: "Judges vote on step output", Lane: LaneCall, Status: "waiting",
			Goal:   "Two judges score a step's output against its acceptance; a split vote asks the captain.",
			Ticket: "#898", Captain: "captain-judge-panel", Revision: 6, Created: at(26 * time.Hour),
			Steps: []MissionStep{
				passed("S01", "Judge seat and prompt", "pi", "claude-opus-5-5", "cmd: go test ./internal/app/verify/..."),
				awaiting(passed("S02", "Vote and tie-break", "codex", "gpt-5-codex", "cmd: go test ./internal/app/verify/...")),
				waiting("S03", "Show votes on the checkpoint post", "codex", "gpt-5-codex", "cmd: go test ./internal/ui/holotable/..."),
			},
			Gates: []MissionGate{{ID: "C01", After: "S02", Question: "Is a 1–1 split the right point to ask you?", Status: "pending"}},
		},
		{
			Handle: "dotfiles/rex-tabs", Repo: demoRepo, Title: "Worktree tabs share one Rex session", Lane: LaneRunning, Status: "running",
			Goal: "Every worktree opens as a tab in the repo's Rex session.", Ticket: "#934", Captain: "captain-rex-tabs", Revision: 3, Created: at(3 * time.Hour),
			Steps: []MissionStep{
				passed("S01", "Tab registry", "codex", "gpt-5-codex"),
				{ID: "S02", Title: "Reuse an open tab", Needs: []string{"S01"}, Status: "running", Live: true, Harness: "claude", Model: "claude-opus-5-5", Running: "claude-opus-5-5",
					Agent: "trooper-rex-tabs-1", Budget: 3, Checks: []MissionCheck{{Name: "cmd: go test ./internal/adapters/rex/..."}},
					Attempts: []MissionAttempt{{ID: "run-2", Model: "claude-opus-5-5", Agent: "trooper-rex-tabs-1", Status: "running", Started: at(20 * time.Minute), Active: true}}},
				{ID: "S03", Title: "Name tabs after their branch", Needs: []string{"S01"}, Status: "running", Live: true, Harness: "codex", Model: "gpt-5-codex", Running: "gpt-5-codex",
					Agent: "trooper-rex-tabs-2", Budget: 3, Checks: []MissionCheck{{Name: "cmd: go test ./internal/app/rextabs/..."}},
					Attempts: []MissionAttempt{{ID: "run-3", Model: "gpt-5-codex", Agent: "trooper-rex-tabs-2", Status: "running", Started: at(18 * time.Minute), Active: true}}},
				after(waiting("S04", "Close tabs with their worktree", "codex", "gpt-5-codex"), "S02"),
				after(waiting("S05", "Update the runbook", "pi", "claude-haiku-5-5")),
				after(waiting("S06", "Drive tape", "pi", "claude-haiku-5-5"), "S03", "S04"),
			},
		},
		{
			Handle: "dotfiles/missions-view", Repo: demoRepo, Title: "A Missions page in holotable", Lane: LaneReady, Status: "ready",
			Goal: "The captain sees every mission by repo, opens one for its steps, verifiers and models, and edits it.", Ticket: "#921", Revision: 2, Created: at(40 * time.Minute),
			Steps: []MissionStep{
				waiting("S01", "Read missions from the bus", "codex", "gpt-5-codex", "cmd: go test ./internal/app/missionboard/..."),
				waiting("S02", "Board and mission page", "claude", "claude-opus-5-5", "cmd: go test ./internal/ui/holotable/..."),
				waiting("S03", "Model picker writes step labels", "codex", "gpt-5-codex"),
			},
		},
		{
			Handle: "dotfiles/bus-cutover", Repo: demoRepo, Title: "The ledger lives on the bus", Lane: LaneDone, Status: "succeeded",
			Goal: "Every mission reads and writes the bus.", Ticket: "#857", Revision: 9, Created: at(72 * time.Hour),
			Steps: []MissionStep{passed("S01", "Bus schema", "codex", "gpt-5-codex"), passed("S02", "Migrate", "codex", "gpt-5-codex")},
		},
		{
			Handle: "mohzi/access-review", Repo: "mohzi", Title: "Quarterly access review", Lane: LaneRunning, Status: "running",
			Goal: "Every production grant has an owner and a reviewed-at date.", Ticket: "MOH-412", Captain: "captain-access-review", Revision: 4, Created: at(6 * time.Hour),
			Steps: []MissionStep{
				passed("S01", "Export grants", "codex", "gpt-5-codex"),
				{ID: "S02", Title: "Match grants to owners", Status: "running", Live: true, Harness: "claude", Model: "claude-opus-5-5", Running: "claude-opus-5-5", Agent: "trooper-access-review-2", Budget: 3,
					Attempts: []MissionAttempt{{ID: "run-2", Model: "claude-opus-5-5", Status: "running", Active: true, Started: at(30 * time.Minute)}}},
			},
		},
	}
}
