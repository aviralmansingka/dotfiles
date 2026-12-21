package main

type check struct {
	Name, Kind, Verdict string
	Harness, Model      string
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
				Checks: []check{{"go test ./internal/adapters/githubsync/...", "check", "pass", "", ""}, {"mission lint", "check", "pass", "", ""}}},
			{ID: "S02", Title: "Diff the fetched spec against the cache", Status: "passed", Harness: "codex", Model: "base", RunWith: "base", Agent: "trooper-2", Attempt: 2, Budget: 3, Ticket: "#914",
				Checks: []check{{"go test ./internal/app/trackersync/...", "check", "pass", "", ""}, {"spec-fit", "judge", "pass", "", ""}}},
			{ID: "S03", Title: "Apply the edit through Redefine", Status: "running", Harness: "claude", Model: "big", RunWith: "base", Agent: "trooper-4", Attempt: 2, Budget: 3, Ticket: "#915",
				Acceptance: "A step edit lands on the bus; an edit to a running step is refused and reverted.",
				Checks:     []check{{"go test ./internal/app/trackersync/...", "check", "fail", "", ""}, {"go test -run Redefine ./internal/domain/...", "check", "pass", "", ""}, {"spec-fit", "judge", "pending", "", ""}}},
			{ID: "S04", Title: "Revert refused edits with a comment", Status: "waiting", Harness: "codex", Model: "base", Agent: "", Budget: 3, Ticket: "#916",
				Checks: []check{{"go test ./internal/adapters/github/...", "check", "", "", ""}, {"tone", "judge", "", "", ""}}},
			{ID: "S05", Title: "Drive tape: edit an issue, see the bus", Status: "waiting", Harness: "codex", Model: "base", Budget: 2, Ticket: "#917",
				Checks: []check{{"scripts/holo-drive tapes/drive/tracker-edit.drive", "check", "", "", ""}}},
		},
		Gates: []gate{{"C01", "S02", "Is the diff granular enough to apply per step?", "accepted"}, {"C02", "S04", "Does the revert comment read well on a real issue?", "not_reached"}},
	},
	{
		Handle: "dotfiles/missions-view", Title: "A Missions page in holotable", Project: "dotfiles/missions", Status: "ready",
		Goal:    "The captain sees every mission by project, opens one for its steps, verifiers and models, and edits it with an agent's proposed diff.",
		Tracker: "github", Ticket: "dotfiles#921", Synced: "3m ago", Age: "20m",
		Steps: []step{
			{ID: "S01", Title: "Read missions by project from the bus", Status: "ready", Harness: "codex", Model: "base", Budget: 3, Ticket: "#922", Checks: []check{{"go test ./internal/ui/holotable/...", "check", "", "", ""}}},
			{ID: "S02", Title: "Render the list and overview", Status: "waiting", Harness: "claude", Model: "big", Budget: 3, Ticket: "#923", Checks: []check{{"go test ./internal/ui/holotable/...", "check", "", "", ""}, {"holo-shot review", "judge", "", "", ""}}},
			{ID: "S03", Title: "Model picker writes step labels", Status: "waiting", Harness: "codex", Model: "base", Budget: 3, Ticket: "#924", Checks: []check{{"go test ./internal/app/define/...", "check", "", "", ""}}},
			{ID: "S04", Title: "Agent edits arrive as a spec diff", Status: "waiting", Harness: "claude", Model: "big", Budget: 3, Ticket: "#925", Checks: []check{{"go test ./internal/ui/holotable/...", "check", "", "", ""}, {"spec-fit", "judge", "", "", ""}}},
		},
		Gates: []gate{{"C01", "S02", "Does the overview read at a glance?", "not_reached"}},
	},
	{
		Handle: "dotfiles/judge-panel", Title: "Judges vote on step output", Project: "dotfiles/missions", Status: "checkpoint",
		Goal:    "Two judges score a step's output against its acceptance; a split vote asks the captain.",
		Tracker: "github", Ticket: "dotfiles#898", Synced: "1m ago", Captain: "captain-3", Age: "1d", Branch: "mission/judge-panel",
		Steps: []step{
			{ID: "S01", Title: "Judge seat and prompt", Status: "passed", Harness: "pi", Model: "big", RunWith: "big", Attempt: 1, Budget: 3, Ticket: "#899", Checks: []check{{"go test ./internal/app/verify/...", "check", "pass", "", ""}}},
			{ID: "S02", Title: "Vote and tie-break", Status: "passed", Harness: "codex", Model: "base", RunWith: "base", Attempt: 1, Budget: 3, Ticket: "#900", Checks: []check{{"go test ./internal/app/verify/...", "check", "pass", "", ""}, {"spec-fit", "judge", "pass", "", ""}}},
			{ID: "S03", Title: "Show votes on the checkpoint post", Status: "waiting", Harness: "codex", Model: "base", Budget: 3, Ticket: "#901", Checks: []check{{"go test ./internal/ui/holotable/...", "check", "", "", ""}}},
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
		Handle: "dotfiles/rex-tabs", Title: "Worktree tabs share one Rex session", Project: "dotfiles/holotable", Status: "running",
		Goal: "Every worktree opens as a tab in the repo's Rex session.", Tracker: "github", Ticket: "dotfiles#934", Synced: "1m ago", Captain: "captain-8", Age: "3h",
		Steps: []step{{ID: "S01", Title: "Tab registry", Status: "passed", Harness: "codex", Model: "base", RunWith: "base"}, {ID: "S02", Title: "Reuse an open tab", Status: "running", Harness: "claude", Model: "big", RunWith: "big", Agent: "trooper-5", Attempt: 1, Budget: 3, Checks: []check{{"go test ./internal/adapters/rex/...", "check", "running", "", ""}, {"spec-fit", "judge", "", "", ""}}}, {ID: "S03", Title: "Tape", Status: "waiting", Harness: "pi", Model: "fast"}},
	},
	{
		Handle: "dotfiles/judge-models", Title: "Judges pick their own model", Project: "dotfiles/missions", Status: "ready",
		Goal: "A judge's model is a label on its check, separate from the step's model.", Tracker: "github", Ticket: "dotfiles#936", Synced: "6m ago", Age: "1h",
		Steps: []step{{ID: "S01", Title: "Judge model label", Status: "ready", Harness: "codex", Model: "base", Budget: 3}, {ID: "S02", Title: "Show it in checks", Status: "waiting", Harness: "codex", Model: "base", Budget: 3}},
	},
	{
		Handle: "dotfiles/linear-sync", Title: "Linear owns the spec for work projects", Project: "dotfiles/missions", Status: "done",
		Goal: "Publish, fetch and project mission specs as Linear issues.", Tracker: "github", Ticket: "dotfiles#853", Synced: "2d ago", Age: "2d",
		Steps: []step{{ID: "S01", Title: "Publish", Status: "passed", Harness: "codex", Model: "base"}, {ID: "S02", Title: "Fetch", Status: "passed", Harness: "codex", Model: "base"}},
	},
	{
		Handle: "dotfiles/phone-missions", Title: "Missions on the phone layout", Project: "dotfiles/holotable", Status: "ready",
		Goal: "The Missions page works at 50 columns.", Tracker: "github", Ticket: "dotfiles#938", Synced: "8m ago", Age: "30m",
		Steps: []step{{ID: "S01", Title: "Narrow cards", Status: "ready", Harness: "claude", Model: "fast", Budget: 2}},
	},
	{
		Handle: "mohzi/access-review", Title: "Quarterly access review", Project: "mohzi/soc2", Status: "running",
		Goal: "Every production grant has an owner and a reviewed-at date, with evidence an auditor accepts.", Tracker: "linear", Ticket: "MOH-412", Synced: "1m ago", Captain: "captain-2", Age: "6h",
		Steps: []step{
			{ID: "S01", Title: "Export grants from AWS and GitHub", Status: "passed", Harness: "codex", Model: "base", RunWith: "base", Attempt: 1, Budget: 3, Ticket: "MOH-413", Checks: []check{{"grants.csv has one row per grant", "check", "pass", "", ""}}},
			{ID: "S02", Title: "Match grants to owners", Status: "running", Harness: "claude", Model: "big", RunWith: "big", Agent: "trooper-6", Attempt: 1, Budget: 3, Ticket: "MOH-414", Checks: []check{{"no grant without an owner", "check", "running", "", ""}, {"auditor-fit", "judge", "", "", ""}}},
			{ID: "S03", Title: "Draft the review packet", Status: "waiting", Harness: "pi", Model: "base", Budget: 2, Ticket: "MOH-415", Checks: []check{{"auditor-fit", "judge", "", "", ""}}},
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

func inProject(key string) []mission {
	var out []mission
	for _, m := range missions {
		if m.Project == key || projectOf(m.Project).Repo == key {
			out = append(out, m)
		}
	}
	return out
}

var tabs = []struct{ Repo, Tab string }{
	{"dotfiles", "dotfiles · missions-view"},
	{"mohzi", "mohzi · soc2-evidence"},
	{"sandbox", "sandbox · main"},
}

func scopes(repo string) []project {
	out := []project{{Key: repo, Repo: repo}}
	for _, p := range projects {
		if p.Repo == repo && p.Scope != "" {
			out = append(out, p)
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
	return project{Key: key, Repo: key}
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

type modelOpt struct{ Name, Note string }

var harnessModels = map[string][]modelOpt{
	"claude": {{"claude-opus-5-5", "hard steps, retries"}, {"claude-sonnet-5-5", "default trooper"}, {"claude-haiku-5-5", "tapes, small edits"}},
	"codex":  {{"gpt-5-codex", "default trooper"}, {"gpt-5", "long reasoning"}},
	"pi":     {{"claude-opus-5-5", "captains, judges"}, {"claude-sonnet-5-5", "default"}, {"claude-haiku-5-5", "cheap judges"}, {"gpt-5", "second opinion"}},
}

var aliases = map[string]map[string]string{
	"claude": {"big": "claude-opus-5-5", "base": "claude-sonnet-5-5", "fast": "claude-haiku-5-5"},
	"codex":  {"big": "gpt-5", "base": "gpt-5-codex", "fast": "gpt-5-codex"},
	"pi":     {"big": "claude-opus-5-5", "base": "claude-sonnet-5-5", "fast": "claude-haiku-5-5"},
}

func realModel(h, a string) string {
	if r, ok := aliases[h][a]; ok {
		return r
	}
	return a
}

func init() {
	for mi := range missions {
		for si := range missions[mi].Steps {
			s := &missions[mi].Steps[si]
			s.Model = realModel(s.Harness, s.Model)
			if s.RunWith != "" {
				s.RunWith = realModel(s.Harness, s.RunWith)
			}
			for ci := range s.Checks {
				c := &s.Checks[ci]
				if c.Kind == "judge" {
					c.Harness, c.Model = "pi", "claude-opus-5-5"
					if c.Name == "tone" {
						c.Model = "claude-haiku-5-5"
					}
				}
			}
		}
	}
}

var harnesses = []string{"pi", "claude", "codex"}
