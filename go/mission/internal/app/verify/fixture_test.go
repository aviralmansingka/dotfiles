package verify

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/pisession"
	"mission.local/prototype/internal/adapters/rex"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/app/watch"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/proc"
)

const successBrief = "# Result\n\n## Outcome\nPassed\n\n## Summary\nSummarize the patch.\n\n## Changes\nAdded a tracked file.\n\n## Evidence\n- https://example.invalid/evidence\n"
const failureBrief = successBrief + "\n## Cause\nThe fixture failed.\n\n## What was tried\nRan the fixture.\n\n## Next time\nCheck the input.\n"

var stubExe string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mission-app-")
	if err != nil {
		panic(err)
	}
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "MISSION_") && key != "MISSION_TEST_POSTGRES" && key != "MISSION_TEST_S3" {
			os.Unsetenv(key)
		}
	}
	if os.Getenv("USER") == "" {
		os.Setenv("USER", "mission-test")
	}
	os.Setenv("MISSION_BUS", filepath.Join(dir, "bus.db"))
	stubExe = filepath.Join(dir, "mission")
	if err := os.WriteFile(stubExe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		panic(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\necho 'no Rex server' >&2\nexit 4\n"), 0o755); err != nil {
		panic(err)
	}
	os.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func openSQLite(ctx context.Context, path string) (*sqlitebus.Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return sqlitebus.Open(ctx, path, blobstore.Dir(abs+".files"))
}

type testBus struct {
	once  sync.Once
	store *sqlitebus.Store
	err   error
}

func (b *testBus) open() (*sqlitebus.Store, error) {
	b.once.Do(func() { b.store, b.err = openSQLite(context.Background(), os.Getenv("MISSION_BUS")) })
	return b.store, b.err
}

func (b *testBus) bus() (bus.Store, error) {
	st, e := b.open()
	if e != nil {
		return nil, e
	}
	return st, nil
}

func (b *testBus) Beat(run string, at time.Time) error {
	st, e := b.open()
	if e != nil {
		return e
	}
	return st.Beat(context.Background(), run, at)
}

func (b *testBus) LastBeat(run string) (time.Time, bool, error) {
	st, e := b.open()
	if e != nil {
		return time.Time{}, false, e
	}
	return st.LastBeat(context.Background(), run)
}

type testApp struct {
	Records     ledger.Records
	Repos       missions.Registry
	Files       artifacts.Files
	Definitions define.Definitions
	Format      define.Format
	Outbox      ledger.Outbox
	Checkouts   git.Checkouts
	Refs        git.Refs
	Changes     claims.Changes
	Host        git.Host
	Identity    git.Identity
	Sessions    claims.Sessions
	Worktrees   claims.Worktrees
	Branches    claims.Branches
	Tracked     func(mission.Repo) bool
	Push        func(string) error
	Checks      mission.Checker
	Beats       bus.Heartbeats
	Rex         seat.Rex
	Procs       proc.Starter
	Bus         func() (bus.Store, error)
	Exe         string
	BeatEvery   time.Duration
	Version     func() string
	Writer      string
	*ledger.Ledger
	*claims.Worktree
	*claims.Claims
	*claims.Reports
	*seat.Seats
	*watch.Watcher
	*sortie.Captains
	*sortie.Sorties
	*Verifier
	*review.Review
	*define.Definer
}

func newApp(store *missionstore.Store, writer string) *testApp {
	b := &testBus{}
	git, worktrees := gitworktree.Catalog{}, gitworktree.Workspace{}
	s := &testApp{Records: store, Repos: store, Files: store, Definitions: store, Format: store, Outbox: store, Checkouts: git, Refs: git, Changes: git, Host: git, Identity: git, Sessions: pisession.Headers{}, Worktrees: worktrees, Branches: worktrees, Checks: checks.New(), Beats: b, Rex: rex.CLI{}, Procs: osproc.Starter{}, Bus: b.bus, Exe: stubExe, BeatEvery: 30 * time.Second, Version: func() string { return "test" }, Writer: writer}
	s.wire()
	return s
}

func (s *testApp) wire() {
	s.Ledger = &ledger.Ledger{Records: s.Records, Repos: s.Repos, Files: s.Files, Outbox: s.Outbox, Checkouts: s.Checkouts, Refs: s.Refs, Tracked: s.Tracked, Push: s.Push, Bus: s.Bus, Writer: s.Writer}
	s.Worktree = &claims.Worktree{Ledger: s.Ledger, Repos: s.Repos, Checkouts: s.Checkouts, Refs: s.Refs, Worktrees: s.Worktrees, Branches: s.Branches, Changes: s.Changes, Files: s.Files, Host: s.Host}
	s.Claims = &claims.Claims{Ledger: s.Ledger, Worktree: s.Worktree, Repos: s.Repos, Checkouts: s.Checkouts, Beats: s.Beats, Host: s.Host, Files: s.Files, Sessions: s.Sessions, Exe: s.Exe, Version: s.Version}
	s.Reports = &claims.Reports{Ledger: s.Ledger, Files: s.Files}
	s.Seats = &seat.Seats{Homes: seat.Homes{Rex: s.Rex}, Procs: s.Procs, Files: s.Files, Exe: s.Exe}
	s.Watcher = &watch.Watcher{Ledger: s.Ledger, Beats: s.Beats, Host: s.Host, Bus: s.Bus}
	s.Captains = &sortie.Captains{Ledger: s.Ledger, Worktree: s.Worktree, Seats: s.Seats, Files: s.Files, Repos: s.Repos, Host: s.Host, Procs: s.Procs, Watcher: s.Watcher, Beats: s.Beats, Bus: s.Bus, Exe: s.Exe, BeatEvery: s.BeatEvery}
	s.Sorties = &sortie.Sorties{Ledger: s.Ledger, Captains: s.Captains, Claims: s.Claims, Worktree: s.Worktree, Seats: s.Seats, Files: s.Files, Host: s.Host}
	s.Verifier = &Verifier{Ledger: s.Ledger, Claims: s.Claims, Reports: s.Reports, Worktree: s.Worktree, Checks: s.Checks, Checkouts: s.Checkouts, Refs: s.Refs, Files: s.Files, Repos: s.Repos, Identity: s.Identity, Sorties: s.Sorties}
	s.Review = &review.Review{Ledger: s.Ledger, Evidence: s.Verifier, Files: s.Files, Identity: s.Identity}
	s.Definer = &define.Definer{Ledger: s.Ledger, Records: s.Records, Definitions: s.Definitions, Files: s.Files, Format: s.Format}
}

func load(t *testing.T, s *testApp, h string) mission.Record {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	return r
}

func openApp(t *testing.T, vault string) (*testApp, error) {
	t.Helper()
	store, e := openStore(t, vault)
	if e != nil {
		return nil, e
	}
	return newApp(store, "mission"), nil
}

func openStore(t *testing.T, vault string) (*missionstore.Store, error) {
	t.Helper()
	v, e := statefs.Open(vault)
	if e != nil {
		return nil, e
	}
	b, e := openSQLite(context.Background(), filepath.Join(v.Root(), "ledger.db"))
	if e != nil {
		return nil, e
	}
	t.Cleanup(func() { b.Close() })
	return &missionstore.Store{Files: v, Format: v, Edits: v, Runtime: b, Queue: b, Registry: b}, nil
}

func fixture(t *testing.T, labels ...mission.Labels) (*testApp, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.addRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: "test-mission", Title: "Test mission", Goal: "Preserve execution evidence", Kind: "research", Steps: []mission.Step{{Title: "Inspect", Output: "result.md"}, {Title: "Propose", Output: "proposal.md"}}, Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Proceed?"}}}
	if len(labels) > 0 {
		m.Labels = labels[0]
	}
	r, e := s.Create(m)
	must(t, e)
	return s, r.Handle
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

func (s *testApp) mutate(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.Update(handle, fn)
}

func (s *testApp) path(parts ...string) (string, error) { return s.Files.Path(parts...) }
func (s *testApp) dir(handle string) (string, error)    { return s.Files.Dir(handle) }
func (s *testApp) Artifacts(c mission.Claim) string     { return s.Files.Artifacts(c) }

func (s *testApp) addRepo(slug, checkout, remote string) (mission.Repo, error) {
	return s.Repos.AddRepo(slug, checkout, remote)
}

func claimTest(t *testing.T, s *testApp, h string) mission.Claim {
	t.Helper()
	c, e := s.Claim(h, "", claims.RunSpec{Actor: "scout", SessionID: "session-test"})
	must(t, e)
	return c
}

func result(t *testing.T, s *testApp, c mission.Claim, text string) {
	t.Helper()
	must(t, statefs.AtomicWrite(s.Artifacts(c), []byte(text)))
}

type stepDef struct{ Step mission.Step }

func (s *testApp) step(h, id string) (stepDef, error) {
	r, e := s.Load(h)
	if e != nil {
		return stepDef{}, e
	}
	i, e := r.Mission.StepIndex(id)
	if e != nil {
		return stepDef{}, e
	}
	return stepDef{r.Mission.Steps[i]}, nil
}

func (s *testApp) checkpoint(h, id, decision, note, actor string, revision int) (mission.Record, error) {
	out, e := s.Decide(review.Request{Handle: h, ID: id, Decision: mission.Ruling(decision), Note: note, Actor: actor, Revision: revision})
	return out.Record, e
}

func piFixture(t *testing.T) (*testApp, string, mission.PiAttachment) {
	t.Helper()
	s, h := fixture(t)
	root := t.TempDir()
	gitFixture(t, root, "init", "-b", "main")
	gitFixture(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "fixture")
	_, e := s.addRepo("dotfiles", root, "")
	must(t, e)
	r, e := s.Workspace(h, "", "main", t.TempDir())
	must(t, e)
	p := mission.PiAttachment{SessionID: "pi-session", Cwd: r.State.Runtime.Cwd, Workspace: "repo-workspace", Pane: "repo-workspace:p1", Agent: "scout"}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	p.SessionFile = filepath.Join(dir, "session.jsonl")
	piHeader(t, p)
	return s, h, p
}

func piHeader(t *testing.T, p mission.PiAttachment) {
	t.Helper()
	b, e := json.Marshal(map[string]string{"type": "session", "id": p.SessionID, "cwd": p.Cwd})
	must(t, e)
	must(t, os.WriteFile(p.SessionFile, append(b, 10), 0600))
}

func storedDoc(t *testing.T, s *testApp, h string) missions.Doc {
	t.Helper()
	d, e := s.Records.(*missionstore.Store).Runtime.Mission(context.Background(), h)
	must(t, e)
	return d
}

func rewriteState(t *testing.T, s *testApp, h string, fn func(string) string) {
	t.Helper()
	d := storedDoc(t, s, h)
	d.State = fn(d.State)
	d.Revision++
	_, e := s.Records.(*missionstore.Store).Runtime.SaveMission(context.Background(), d, d.Revision-1, "test", nil)
	must(t, e)
}

func editOutside(t *testing.T, s *testApp, h, note string) {
	t.Helper()
	_, e := s.Records.Update(h, "outside", func(r *mission.Record) error {
		r.DefinitionHash = mission.Digest([]byte(note))
		return nil
	})
	must(t, e)
}
