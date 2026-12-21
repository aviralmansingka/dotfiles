package main

type check struct {
	Name, Kind, Verdict string
}

type step struct {
	ID, Title, Status       string
	Harness, Model, RunWith string
	Agent                   string
	Attempt, Budget         int
	Checks                  []check
	Acceptance              string
	Ticket                  string
}

type gate struct {
	ID, After, Question, Status string
}

type mission struct {
	Handle, Title, Goal, Project, Status string
	Tracker, Ticket, Synced              string
	Captain, Age, Branch                 string
	Steps                                []step
	Gates                                []gate
}

type project struct {
	Key, Repo, Scope, Tracker, Where string
}

var projects = []project{
	{"all", "", "", "", ""},
	{"dotfiles/missions", "dotfiles", "Missions", "github", "aviralmansingka/dotfiles"},
	{"dotfiles/holotable", "dotfiles", "Holotable", "github", "aviralmansingka/dotfiles"},
	{"mohzi/soc2", "mohzi", "SOC2", "linear", "MOH · SOC2"},
	{"sandbox", "sandbox", "", "github", "aviral/sandbox"},
}

var missions = []mission{
	{
		Handle: "dotfiles/tracker-sync", Title: "Tracker edits flow back to the bus", Project: "dotfiles/missions", Status: "running",
		Goal:    "A person edits a mission's issue or sub-issues in GitHub, and the bus picks up the new spec within a minute. An edit the domain refuses is reverted on the issue with a comment saying why.",
		Tracker: "github", Ticket: "dotfiles#912", Synced: "40s ago", Captain: "captain-7", Age: "2h", Branch: "mission/tracker-sync",
		Steps: []step{
			{ID: "S01", Title: "Poll issue and sub-issue updated_at", Status: "passed", Harness: "codex", Model: "base", RunWith: "base", Agent: "trooper-2", Attempt: 1, Budget: 3, Ticket: "#913",
				Checks: []check{{"go test ./internal/adapters/githubsync/...", "check", "pass"}, {"mission lint", "check", "pass"}}},
			{ID: "S02", Title: "Diff the fetched spec against the cache", Status: "passed", Harness: "codex", Model: "base", RunWith: "base", Agent: "trooper-2", Attempt: 2, Budget: 3, Ticket: "#914",
				Checks: []check{{"go test ./internal/app/trackersync/...", "check", "pass"}, {"spec-fit", "judge", "pass"}}},
			{ID: "S03", Title: "Apply the edit through Redefine", Status: "running", Harness: "claude", Model: "big", RunWith: "base", Agent: "trooper-4", Attempt: 2, Budget: 3, Ticket: "#915",
				Acceptance: "A step edit lands on the bus; an edit to a running step is refused and reverted.",
				Checks:     []check{{"go test ./internal/app/trackersync/...", "check", "fail"}, {"go test -run Redefine ./internal/domain/...", "check", "pass"}, {"spec-fit", "judge", "pending"}}},
			{ID: "S04", Title: "Revert refused edits with a comment", Status: "waiting", Harness: "codex", Model: "base", Agent: "", Budget: 3, Ticket: "#916",
				Checks: []check{{"go test ./internal/adapters/github/...", "check", ""}, {"tone", "judge", ""}}},
			{ID: "S05", Title: "Drive tape: edit an issue, see the bus", Status: "waiting", Harness: "pi", Model: "fast", Budget: 2, Ticket: "#917",
				Checks: []check{{"scripts/holo-drive tapes/drive/tracker-edit.drive", "check", ""}}},
		},
		Gates: []gate{{"C01", "S02", "Is the diff granular enough to apply per step?", "accepted"}, {"C02", "S04", "Does the revert comment read well on a real issue?", "not_reached"}},
	},
	{
		Handle: "dotfiles/missions-view", Title: "A Missions page in holotable", Project: "dotfiles/missions", Status: "ready",
		Goal:    "The captain sees every mission by project, opens one for its steps, verifiers and models, and edits it with an agent's proposed diff.",
		Tracker: "github", Ticket: "dotfiles#921", Synced: "3m ago", Age: "20m",
		Steps: []step{
			{ID: "S01", Title: "Read missions by project from the bus", Status: "ready", Harness: "codex", Model: "base", Budget: 3, Ticket: "#922", Checks: []check{{"go test ./internal/ui/holotable/...", "check", ""}}},
			{ID: "S02", Title: "Render the list and overview", Status: "waiting", Harness: "claude", Model: "big", Budget: 3, Ticket: "#923", Checks: []check{{"go test ./internal/ui/holotable/...", "check", ""}, {"holo-shot review", "judge", ""}}},
			{ID: "S03", Title: "Model picker writes step labels", Status: "waiting", Harness: "codex", Model: "base", Budget: 3, Ticket: "#924", Checks: []check{{"go test ./internal/app/define/...", "check", ""}}},
			{ID: "S04", Title: "Agent edits arrive as a spec diff", Status: "waiting", Harness: "claude", Model: "big", Budget: 3, Ticket: "#925", Checks: []check{{"go test ./internal/ui/holotable/...", "check", ""}, {"spec-fit", "judge", ""}}},
		},
		Gates: []gate{{"C01", "S02", "Does the overview read at a glance?", "not_reached"}},
	},
	{
		Handle: "dotfiles/judge-panel", Title: "Judges vote on step output", Project: "dotfiles/missions", Status: "checkpoint",
		Goal:    "Two judges score a step's output against its acceptance; a split vote asks the captain.",
		Tracker: "github", Ticket: "dotfiles#898", Synced: "1m ago", Captain: "captain-3", Age: "1d", Branch: "mission/judge-panel",
		Steps: []step{
			{ID: "S01", Title: "Judge seat and prompt", Status: "passed", Harness: "pi", Model: "big", RunWith: "big", Attempt: 1, Budget: 3, Ticket: "#899", Checks: []check{{"go test ./internal/app/verify/...", "check", "pass"}}},
			{ID: "S02", Title: "Vote and tie-break", Status: "passed", Harness: "codex", Model: "base", RunWith: "base", Attempt: 1, Budget: 3, Ticket: "#900", Checks: []check{{"go test ./internal/app/verify/...", "check", "pass"}, {"spec-fit", "judge", "pass"}}},
			{ID: "S03", Title: "Show votes on the checkpoint post", Status: "waiting", Harness: "codex", Model: "base", Budget: 3, Ticket: "#901", Checks: []check{{"go test ./internal/ui/holotable/...", "check", ""}}},
		},
		Gates: []gate{{"C01", "S02", "Is a 1–1 split the right point to ask you?", "pending"}},
	},
	{
		Handle: "dotfiles/bus-cutover", Title: "The ledger lives on the bus", Project: "dotfiles/missions", Status: "done",
		Goal: "Every mission reads and writes the bus; mission migrate moves the vault ledger.", Tracker: "github", Ticket: "dotfiles#857", Synced: "1d ago", Age: "3d",
		Steps: []step{{ID: "S01", Title: "Bus schema", Status: "passed", Harness: "codex", Model: "base"}, {ID: "S02", Title: "Migrate", Status: "passed", Harness: "codex", Model: "base"}, {ID: "S03", Title: "Cut over", Status: "passed", Harness: "claude", Model: "big"}},
	},
	{
		Handle: "dotfiles/inbox-snooze", Title: "Snooze a thread from the inbox", Project: "dotfiles/holotable", Status: "running",
		Goal: "z snoozes the open thread until a chosen time.", Tracker: "github", Ticket: "dotfiles#930", Synced: "2m ago", Captain: "captain-9", Age: "5h",
		Steps: []step{{ID: "S01", Title: "Snooze store", Status: "passed", Harness: "codex", Model: "base", RunWith: "base"}, {ID: "S02", Title: "Picker", Status: "running", Harness: "codex", Model: "fast", RunWith: "fast", Agent: "trooper-1", Attempt: 1, Budget: 3}, {ID: "S03", Title: "Tape", Status: "waiting", Harness: "pi", Model: "fast"}},
	},
	{
		Handle: "mohzi/access-review", Title: "Quarterly access review", Project: "mohzi/soc2", Status: "running",
		Goal: "Every production grant has an owner and a reviewed-at date, with evidence an auditor accepts.", Tracker: "linear", Ticket: "MOH-412", Synced: "1m ago", Captain: "captain-2", Age: "6h",
		Steps: []step{
			{ID: "S01", Title: "Export grants from AWS and GitHub", Status: "passed", Harness: "codex", Model: "base", RunWith: "base", Attempt: 1, Budget: 3, Ticket: "MOH-413", Checks: []check{{"grants.csv has one row per grant", "check", "pass"}}},
			{ID: "S02", Title: "Match grants to owners", Status: "running", Harness: "claude", Model: "big", RunWith: "big", Agent: "trooper-6", Attempt: 1, Budget: 3, Ticket: "MOH-414", Checks: []check{{"no grant without an owner", "check", "running"}, {"auditor-fit", "judge", ""}}},
			{ID: "S03", Title: "Draft the review packet", Status: "waiting", Harness: "pi", Model: "base", Budget: 2, Ticket: "MOH-415", Checks: []check{{"auditor-fit", "judge", ""}}},
		},
		Gates: []gate{{"C01", "S03", "Send the packet to the auditor?", "not_reached"}},
	},
	{
		Handle: "mohzi/vendor-inventory", Title: "Vendor inventory with DPAs", Project: "mohzi/soc2", Status: "ready",
		Goal: "List every vendor that touches customer data, with its DPA and review date.", Tracker: "linear", Ticket: "MOH-420", Synced: "9m ago", Age: "1d",
		Steps: []step{{ID: "S01", Title: "Pull vendors from billing", Status: "ready", Harness: "codex", Model: "base", Budget: 3}, {ID: "S02", Title: "Find each DPA", Status: "waiting", Harness: "claude", Model: "big", Budget: 3}},
	},
	{
		Handle: "mohzi/policy-pack", Title: "Policy pack v2", Project: "mohzi/soc2", Status: "checkpoint",
		Goal: "Refresh the eight core policies against the new control set.", Tracker: "linear", Ticket: "MOH-388", Synced: "4m ago", Captain: "captain-5", Age: "2d",
		Steps: []step{{ID: "S01", Title: "Diff controls", Status: "passed", Harness: "pi", Model: "big"}, {ID: "S02", Title: "Redline policies", Status: "needs_changes", Harness: "claude", Model: "big"}},
		Gates: []gate{{"C01", "S02", "Approve the redlines?", "pending"}},
	},
	{
		Handle: "sandbox/harness-smoke", Title: "Harness smoke", Project: "sandbox", Status: "running",
		Goal: "Run a step end to end on every harness.", Tracker: "github", Ticket: "sandbox#4", Synced: "5m ago", Captain: "captain-1", Age: "22h",
		Steps: []step{{ID: "S01", Title: "Pick the next harness", Status: "passed", Harness: "codex", Model: "base"}, {ID: "S02", Title: "Write its brief", Status: "passed", Harness: "codex", Model: "base"}, {ID: "S03", Title: "Run a step end to end", Status: "running", Harness: "codex", Model: "base", RunWith: "base", Agent: "trooper-3", Attempt: 3, Budget: 3}, {ID: "S04", Title: "Report what broke", Status: "waiting", Harness: "codex", Model: "base"}},
	},
}

func inProject(p string) []mission {
	var out []mission
	for _, m := range missions {
		if p == "all" || m.Project == p {
			out = append(out, m)
		}
	}
	return out
}

func projectOf(key string) project {
	for _, p := range projects {
		if p.Key == key {
			return p
		}
	}
	return projects[0]
}

func countStatus(p, s string) int {
	n := 0
	for _, m := range inProject(p) {
		if m.Status == s {
			n++
		}
	}
	return n
}

func progress(m mission) (int, int) {
	done := 0
	for _, s := range m.Steps {
		if s.Status == "passed" {
			done++
		}
	}
	return done, len(m.Steps)
}

func current(m mission) *step {
	for i, s := range m.Steps {
		if s.Status == "running" || s.Status == "needs_changes" {
			return &m.Steps[i]
		}
	}
	for i, s := range m.Steps {
		if s.Status == "ready" {
			return &m.Steps[i]
		}
	}
	return nil
}

var models = []struct{ Name, Note string }{
	{"fast", "quick edits, tapes, lint fixes"},
	{"base", "default trooper"},
	{"big", "hard steps, judges, retries"},
}

var harnesses = []string{"pi", "claude", "codex"}
