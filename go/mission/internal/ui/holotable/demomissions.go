package holotable

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"mission.local/prototype/internal/app/proposals"
	"mission.local/prototype/internal/domain/mission"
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

func (d *DemoMissions) AskEdit(_ context.Context, handle, text, actor string) error {
	return d.thread(handle, func(c *MissionCard) error {
		c.Edits = append(c.Edits, proposals.Note{ID: nextNote(c), Author: actor, At: time.Now(), Text: text})
		return nil
	})
}

func (d *DemoMissions) AcceptEdit(_ context.Context, handle string, id int64, actor string) error {
	return d.decide(handle, id, proposals.Accepted, "", actor)
}

func (d *DemoMissions) SendBackEdit(_ context.Context, handle string, id int64, feedback, actor string) error {
	return d.decide(handle, id, proposals.SentBack, feedback, actor)
}

func (d *DemoMissions) Accept(handle, checkpoint, _, _ string) (string, error) {
	return checkpoint + " approved; " + handle + " goes on", d.settleGate(handle, checkpoint, "accepted")
}

func (d *DemoMissions) SendBack(handle, checkpoint, _, _ string) (string, error) {
	return checkpoint + " sent back; its step starts over", d.settleGate(handle, checkpoint, "changes_requested")
}

func (d *DemoMissions) Work(ctx context.Context) {
	doing := []string{"Reading tabs.go", "Editing tabs.go", "Running go test", "Editing tabs_test.go"}
	for i := 1; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Second):
			d.edit("dotfiles/rex-tabs", "S02", func(s *MissionStep) { s.Doing = doing[i%len(doing)] })
		}
	}
}

func (d *DemoMissions) settleGate(handle, checkpoint, status string) error {
	return d.thread(handle, func(c *MissionCard) error {
		g := slices.IndexFunc(c.Gates, func(g MissionGate) bool { return g.ID == checkpoint && g.Status == "pending" })
		if g < 0 {
			return mission.Problem("not_found", "checkpoint %s is not waiting", checkpoint)
		}
		c.Gates, c.Steps = slices.Clone(c.Gates), slices.Clone(c.Steps)
		c.Gates[g].Status, c.Lane, c.Status = status, LaneRunning, "running"
		next := slices.IndexFunc(c.Steps, func(s MissionStep) bool {
			return status == "accepted" && s.Status == "pending" || status != "accepted" && s.ID == c.Gates[g].After
		})
		if next >= 0 {
			s := &c.Steps[next]
			s.Status, s.Live, s.Working, s.Running, s.Frozen, s.Retry = "running", true, true, s.Model, "", true
			s.Attempts = append(slices.Clone(s.Attempts), MissionAttempt{ID: "run-demo", Model: s.Model, Status: "running", Started: time.Now(), Active: true})
		}
		return nil
	})
}

func (d *DemoMissions) decide(handle string, id int64, state proposals.State, text, actor string) error {
	return d.thread(handle, func(c *MissionCard) error {
		i := slices.IndexFunc(c.Edits, func(n proposals.Note) bool { return n.ID == id && n.Edit != nil })
		if i < 0 {
			return mission.Problem("not_found", "message %d is not a spec edit", id)
		}
		e := *c.Edits[i].Edit
		e.State = state
		c.Edits[i].Edit = &e
		c.Edits = append(c.Edits, proposals.Note{ID: nextNote(c), Author: actor, At: time.Now(), Text: text,
			Decision: &proposals.Decision{Accepted: state == proposals.Accepted, Number: e.Number, Version: e.Version}})
		if state == proposals.SentBack {
			next := e
			next.State, next.Version = proposals.Pending, e.Version+1
			c.Edits = append(c.Edits, proposals.Note{ID: nextNote(c), Author: DemoUser + "/commander", At: time.Now(), Text: "Revised as you asked.", Edit: &next})
		}
		return nil
	})
}

func (d *DemoMissions) Brief(context.Context, string) ([]byte, error) {
	return nil, errDemoMission
}

func (d *DemoMissions) Define(context.Context, string, []byte, []byte) error { return errDemoMission }

var errDemoMission = errors.New("demo missions take no mission commands")

func nextNote(c *MissionCard) int64 { return int64(len(c.Edits) + 1) }

func (d *DemoMissions) thread(handle string, change func(*MissionCard) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.cards, func(c MissionCard) bool { return c.Handle == handle })
	if i < 0 {
		return mission.Problem("not_found", "no mission %s", handle)
	}
	d.cards[i].Edits = slices.Clone(d.cards[i].Edits)
	if err := change(&d.cards[i]); err != nil {
		return err
	}
	d.version++
	close(d.changed)
	d.changed = make(chan struct{})
	return nil
}

func demoEdits(at func(time.Duration) time.Time) []proposals.Note {
	cody := DemoUser + "/commander"
	return []proposals.Note{
		{ID: 1, Author: cody, At: at(40 * time.Minute), Text: "One change to S05's labels.",
			Edit: &proposals.Edit{Number: 1, Version: 1, Title: "Run the drive tape on pi", State: proposals.Accepted,
				Hunks: []proposals.Hunk{{Part: "S05 · Drive tape: edit an issue, see the bus", Lines: []string{"- Labels: harness:codex, model:gpt-5-codex", "+ Labels: harness:pi, model:claude-haiku-5-5"}}}}},
		{ID: 2, Author: DemoUser, At: at(38 * time.Minute), Decision: &proposals.Decision{Accepted: true, Number: 1, Version: 1}},
		{ID: 3, Author: DemoUser, At: at(9 * time.Minute), Text: "S04's revert comment has to read well. Stop there so I can look."},
		{ID: 4, Author: cody, At: at(7 * time.Minute), Text: "Edit #2 pins the restored text in S04's acceptance and adds a second question to C02, which already stops after it.",
			Edit: &proposals.Edit{Number: 2, Version: 1, Title: "Pin what a revert restores", State: proposals.Pending, Hunks: []proposals.Hunk{
				{Part: "S04 · Revert refused edits with a comment", Lines: []string{"  ## Acceptance", "- The revert comment says why.", "+ The issue body is restored byte for byte, and the comment names the refused change and why."}},
				{Part: "C02", Lines: []string{"- Does the revert comment read well on a real issue?", "+ Does the revert comment read well on a real issue, and is the old text back?"}},
			}}},
	}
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
	times := map[string][2]time.Duration{"S01": {118 * time.Minute, 96 * time.Minute}, "S02": {94 * time.Minute, 62 * time.Minute}}
	passed := func(id, title, harness, model string, checks ...string) MissionStep {
		s := MissionStep{ID: id, Title: title, Status: "passed", Harness: harness, Model: model, Budget: 3, Frozen: "it is merged and frozen", Judged: "it is merged and frozen",
			Attempts: []MissionAttempt{{ID: "run-1", Model: model, Status: "succeeded", Started: at(times[id][0]), Ended: at(times[id][1])}}}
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
	return movable([]MissionCard{
		{
			Handle: "dotfiles/tracker-sync", Repo: demoRepo, Title: "Tracker edits flow back to the bus", Lane: LaneRunning, Status: "running",
			Goal:   "A person edits a mission's issue or sub-issues in GitHub, and the bus picks up the new spec within a minute. An edit the domain refuses is reverted on the issue with a comment saying why.",
			Ticket: "#912", Captain: "captain-tracker-sync", Revision: 14, Created: at(2 * time.Hour), Edits: demoEdits(at),
			Steps: []MissionStep{
				passed("S01", "Poll issue and sub-issue updated_at", "codex", "gpt-5-codex", "cmd: go test ./internal/adapters/githubsync/..."),
				passed("S02", "Diff the fetched spec against the cache", "codex", "gpt-5-codex", "cmd: go test ./internal/app/trackersync/..."),
				{ID: "S03", Title: "Apply the edit through Redefine", Status: "running", Live: true, Working: true, Harness: "claude", Model: "claude-opus-5-5",
					Running: "claude-sonnet-5-5", Agent: "trooper-tracker-sync-4", Budget: 3,
					Acceptance: "A step edit lands on the bus; an edit to a running step is refused and reverted.",
					Checks:     []MissionCheck{{Name: "nonempty-artifact", Verdict: "passed"}, {Name: "cmd: go test ./internal/app/trackersync/...", Verdict: "failed"}, {Name: "cmd: go test -run Redefine ./internal/domain/...", Verdict: "passed"}},
					Attempts: []MissionAttempt{
						{ID: "run-3", Model: "claude-sonnet-5-5", Agent: "trooper-tracker-sync-4", Status: "failed", Note: "TestConflict", Started: at(55 * time.Minute), Ended: at(14 * time.Minute)},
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
				{ID: "S02", Title: "Reuse an open tab", Needs: []string{"S01"}, Status: "running", Live: true, Working: true, Harness: "claude", Model: "claude-opus-5-5", Running: "claude-opus-5-5", Doing: "Reading tabs.go",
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
	})
}

func movable(cards []MissionCard) []MissionCard {
	for i, c := range cards {
		switch c.Status {
		case "ready":
			cards[i].Allows = []mission.Action{"start", "cancel"}
		case "running", "waiting":
			cards[i].Allows = []mission.Action{"stop", "cancel"}
		}
		for j, s := range c.Steps {
			c.Steps[j].Retry = s.Live
		}
	}
	return cards
}
