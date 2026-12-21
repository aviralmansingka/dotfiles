package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

var fixtureBuses sync.Map

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func openApp(t *testing.T, vault string) (*app, error) {
	t.Helper()
	if current := os.Getenv("MISSION_BUS"); current == filepath.Join(ledgerBuild.dir, "bus.db") || fixtureAssigned(current) {
		path := filepath.Join(vault, "bus.db")
		fixtureBuses.Store(path, true)
		t.Setenv("MISSION_BUS", path)
	}
	return loadApp(vault, "mission")
}

func fixtureAssigned(path string) bool {
	_, ok := fixtureBuses.Load(path)
	return ok
}

func editOutside(t *testing.T, s *app, h string) {
	t.Helper()
	_, e := s.Store.Update(h, "outside", func(r *mission.Record) error {
		r.DefinitionHash = "sha256:edited-outside-mission-define"
		return nil
	})
	must(t, e)
}

func fixture(t *testing.T, labels ...mission.Labels) (*app, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.Store.AddRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: "test-mission", Title: "Test mission", Goal: "Preserve execution evidence", Kind: "research", Steps: []mission.Step{{Title: "Inspect", Output: "result.md"}, {Title: "Propose", Output: "proposal.md"}}, Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Proceed?"}}}
	if len(labels) > 0 {
		m.Labels = labels[0]
	}
	r, e := s.ledger().Create(m)
	must(t, e)
	return s, r.Handle
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, e := os.Pipe()
	must(t, e)
	defer r.Close()
	saved := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = saved }()
	read := make(chan string, 1)
	go func() { b, _ := io.ReadAll(r); read <- string(b) }()
	fn()
	must(t, w.Close())
	os.Stdout = saved
	return <-read
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func wantCode(t *testing.T, e error, code string) {
	t.Helper()
	d, ok := e.(*mission.DomainError)
	if !ok || d.Code != code {
		t.Fatalf("want error %s, got %v", code, e)
	}
}

func claimTest(t *testing.T, s *app, h string) mission.Claim {
	t.Helper()
	c, e := s.claims().Claim(h, "", claims.RunSpec{Actor: "scout", SessionID: "session-test"})
	must(t, e)
	return c
}

func result(t *testing.T, s *app, c mission.Claim, text string) {
	t.Helper()
	must(t, statefs.AtomicWrite(s.Store.Artifacts(c), []byte(text)))
}

func pendingFixture(t *testing.T) (*app, string, mission.Claim, mission.Record) {
	t.Helper()
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "First evidence\n")
	r, e := s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	return s, h, c, r
}

func askFixture(t *testing.T) (*app, string, mission.Claim) {
	t.Helper()
	t.Setenv("USER", "ask-test")
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	for _, key := range []string{"MISSION_HANDLE", "MISSION_RUN", "MISSION_ATTEMPT", "MISSION_STEP", "MISSION_ACTOR"} {
		t.Setenv(key, "")
	}
	s, h := fixture(t)
	return s, h, claimTest(t, s, h)
}

func latestRun(t *testing.T, s *app, h string) mission.Attempt {
	t.Helper()
	r, e := s.ledger().Load(h)
	must(t, e)
	return r.State.Attempts[len(r.State.Attempts)-1]
}

func gitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

func checkLeadTools(t *testing.T, tools string) {
	t.Helper()
	list := strings.Split(tools, ",")
	for _, banned := range []string{"edit", "write", "subagent", "subagent_message", "subagents_list", "worktree"} {
		if slices.Contains(list, banned) {
			t.Fatalf("unexpected tool %q: %s", banned, tools)
		}
	}
	if want := "mission,read,grep,find,ls,bash,tool_search,ask_user_question"; tools != want {
		t.Fatalf("tools = %q, want %q", tools, want)
	}
}

func commandCheckMission(check string) mission.Mission {
	return mission.Mission{
		Repo: "dotfiles", Slug: "cmd-check", Title: "Command check", Goal: "Prove the preset", Kind: "implementation",
		Steps: []mission.Step{{ID: "S01", Title: "Prove", Agent: "any", Output: "step-01.md", Checks: []string{check}}},
	}
}

type fakeChecker struct {
	hash     string
	moved    string
	repoErr  error
	fpErr    error
	verdicts map[string]string
	errs     map[string]error
	logs     map[string]string
	runs     []string
}

func (f *fakeChecker) Fingerprint(_ mission.Attempt, _ mission.Step, snap mission.Snapshot) (mission.Snapshot, error) {
	if f.fpErr != nil {
		return snap, f.fpErr
	}
	snap.RepoErr = f.repoErr
	snap.Hash = f.hash
	if f.moved != "" && len(f.runs) > 0 {
		snap.Hash = f.moved
	}
	return snap, nil
}

func (f *fakeChecker) Run(name, _ string, _ mission.Snapshot) (mission.CheckResult, []byte, error) {
	f.runs = append(f.runs, name)
	if e := f.errs[name]; e != nil {
		return mission.CheckResult{Check: name, Version: "1"}, nil, e
	}
	return mission.CheckResult{Check: name, Version: "1", Verdict: mission.Verdict(f.verdicts[name]), Summary: name + " ran"}, []byte(f.logs[name]), nil
}

func fakeStepCheckout(t *testing.T, checks ...string) (*app, string, mission.Claim) {
	t.Helper()
	s, h := fixture(t)
	r, e := s.ledger().Load(h)
	must(t, e)
	next := r.Mission
	next.Steps = append([]mission.Step{}, r.Mission.Steps...)
	next.Steps[0].Checks = checks
	_, e = s.definer().EditMission(h, next, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	result(t, s, c, "# Evidence\n\nThe port decided this.\n")
	return s, h, c
}
