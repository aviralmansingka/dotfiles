package missionstore

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

func open(t *testing.T) (*Store, *missionstest.Fake) {
	t.Helper()
	v, err := statefs.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := missionstest.NewFake()
	s := &Store{Files: v, Format: v, Edits: v, Runtime: f, Queue: f, Registry: f, Host: func() (string, error) { return "lab", nil }}
	return s, f
}

func define(t *testing.T, s *Store, events ...mission.PendingSync) mission.Record {
	t.Helper()
	if _, err := s.AddRepo("sandbox", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	m := mission.Mission{ID: "mission-smoke", Schema: 1, Repo: "sandbox", Slug: "smoke", Title: "Smoke", Goal: "Prove it", Kind: "research",
		Steps: []mission.Step{{Title: "Probe"}}}
	mission.NormalizeMission(&m)
	r, err := s.CreateQueued(m, events)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func code(err error) string {
	var p *mission.DomainError
	if errors.As(err, &p) {
		return p.Code
	}
	return ""
}

func TestCreateReadAndExists(t *testing.T) {
	s, _ := open(t)
	r := define(t, s, mission.PendingSync{ID: "mission-smoke/define", Kind: "define"})
	if r.DefinitionHash == "" || r.State.SpecHash != r.DefinitionHash || r.State.Revision != 1 {
		t.Fatalf("created %+v", r.State)
	}
	got, err := s.Read("sandbox/smoke")
	if err != nil || got.Mission.Title != "Smoke" || len(got.State.Outbox) != 1 || got.State.Steps["S01"].Status != mission.StepPending {
		t.Fatalf("read %+v, %v", got.State, err)
	}
	if _, err := s.CreateQueued(r.Mission, nil); code(err) != "exists" {
		t.Fatalf("second create: %v", err)
	}
	if _, err := s.Read("sandbox/nope"); code(err) != "not_found" {
		t.Fatalf("missing: %v", err)
	}
}

func TestUpdateEnqueuesOnlyNewEventsAndRetriesConflicts(t *testing.T) {
	s, f := open(t)
	define(t, s, mission.PendingSync{ID: "define", Kind: "define"})
	runs := 0
	r, err := s.Update("sandbox/smoke", "test", func(r *mission.Record) error {
		runs++
		if runs == 1 {
			d, _ := f.Mission(context.Background(), "sandbox/smoke")
			d.Revision++
			if _, err := f.SaveMission(context.Background(), d, d.Revision-1, "racer", nil); err != nil {
				t.Fatal(err)
			}
		}
		r.State.Question = "why"
		r.State.Outbox = append(r.State.Outbox, mission.PendingSync{ID: "update", Kind: "update"})
		return nil
	})
	if err != nil || runs != 2 || r.State.Revision != 3 {
		t.Fatalf("update ran %d times to revision %d: %v", runs, r.State.Revision, err)
	}
	q, _ := f.Outbox(context.Background(), "sandbox/smoke")
	if len(q) != 2 || q[0].Event.ID != "define" || q[1].Event.ID != "update" {
		t.Fatalf("outbox %+v", q)
	}
	if got, _ := s.Read("sandbox/smoke"); got.State.Question != "why" {
		t.Fatalf("question = %q", got.State.Question)
	}
	if _, err := s.Update("sandbox/smoke", "test", func(*mission.Record) error { return mission.ErrNoWrite }); err != nil {
		t.Fatal(err)
	}
	if j, _ := f.MissionJournal(context.Background(), "sandbox/smoke"); len(j) != 4 {
		t.Fatalf("journal %+v", j)
	}
}

func TestUpdateGivesUpAfterRepeatedConflicts(t *testing.T) {
	s, f := open(t)
	define(t, s)
	_, err := s.Update("sandbox/smoke", "test", func(r *mission.Record) error {
		d, _ := f.Mission(context.Background(), "sandbox/smoke")
		d.Revision++
		f.SaveMission(context.Background(), d, d.Revision-1, "racer", nil)
		return nil
	})
	if code(err) != "revision_conflict" {
		t.Fatalf("err = %v", err)
	}
}

func TestFlushAcksInOrderAndStopsAtTheFirstFailure(t *testing.T) {
	s, f := open(t)
	define(t, s, mission.PendingSync{ID: "a", Kind: "define"}, mission.PendingSync{ID: "b", Kind: "update"}, mission.PendingSync{ID: "c", Kind: "update"})
	var sent []string
	err := s.Flush("sandbox/smoke", func(r mission.Record, p mission.PendingSync) (*mission.Ticket, error) {
		sent = append(sent, p.ID)
		if p.ID == "b" {
			return nil, errors.New("github: 502")
		}
		return &mission.Ticket{Tracker: "github", ID: "900", URL: "u"}, nil
	})
	if err == nil || len(sent) != 2 {
		t.Fatalf("sent %v, err %v", sent, err)
	}
	q, _ := f.Outbox(context.Background(), "sandbox/smoke")
	if len(q) != 2 || q[0].Event.ID != "b" || q[0].Error != "github: 502" {
		t.Fatalf("outbox %+v", q)
	}
	r, _ := s.Read("sandbox/smoke")
	if r.State.Ticket == nil || r.State.Ticket.ID != "900" {
		t.Fatalf("ticket %+v", r.State.Ticket)
	}
}

func TestProgrammaticReposDefaultToNoTrackerAndGuardSwitches(t *testing.T) {
	s, f := open(t)
	define(t, s)
	r, err := s.Repo("sandbox")
	if err != nil || r.Tracker != "none" || r.Bindings["lab"] == "" {
		t.Fatalf("repo %+v, %v", r, err)
	}
	if _, err := s.Repo("missing"); code(err) != "repo_not_registered" {
		t.Fatalf("missing repo: %v", err)
	}
	gh := mission.TrackerSettings{Tracker: "github", GitHubRepo: "o/sandbox"}
	if _, err := s.AddRepo("sandbox", t.TempDir(), "", gh); err != nil {
		t.Fatalf("switch with no tickets: %v", err)
	}
	f.AckOutbox(context.Background(), "sandbox/smoke", "none", &mission.Ticket{Tracker: "github", ID: "1", URL: "u"})
	if _, err := s.AddRepo("sandbox", t.TempDir(), "", mission.TrackerSettings{Tracker: "linear", LinearTeam: "LAB"}); code(err) != "tracker_in_use" {
		t.Fatalf("switch with a ticket: %v", err)
	}
	if _, err := s.AddRepo("Bad", t.TempDir(), ""); code(err) != "invalid_slug" {
		t.Fatalf("bad slug: %v", err)
	}
	if _, err := s.AddRepo("other", "/does/not/exist", ""); code(err) != "invalid_checkout" {
		t.Fatalf("bad checkout: %v", err)
	}
	all, err := s.Repos()
	if err != nil || len(all) != 1 || all[0].Tracker != "github" {
		t.Fatalf("repos %+v, %v", all, err)
	}
}

type countingBlobs struct {
	blobstore.Dir
	puts map[string]int
}

func (c *countingBlobs) Put(ctx context.Context, sha string, data []byte) error {
	c.puts[sha]++
	return c.Dir.Put(ctx, sha, data)
}

func TestNewEvidenceIsUploadedOnce(t *testing.T) {
	s, _ := open(t)
	blobs := &countingBlobs{Dir: blobstore.Dir(t.TempDir()), puts: map[string]int{}}
	s.Blobs = blobs
	define(t, s)
	data := []byte("probe output\n")
	p, err := s.Path("sandbox", "smoke", "artifacts", "001", "step.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := statefs.AtomicWrite(p, data); err != nil {
		t.Fatal(err)
	}
	attempt := mission.Attempt{ID: "run-1", Sequence: 1, Step: "S01", Status: mission.AttemptRunning, Artifact: "artifacts/001/step.md", ArtifactHash: mission.Digest(data),
		Evidence: []mission.Evidence{{Path: "artifacts/001/missing.log", Hash: mission.Digest([]byte("gone"))}}}
	for range 2 {
		if _, err := s.Update("sandbox/smoke", "test", func(r *mission.Record) error {
			if len(r.State.Attempts) == 0 {
				r.State.Attempts = append(r.State.Attempts, attempt)
			}
			r.State.Question += "?"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	sha := strings.TrimPrefix(mission.Digest(data), "sha256:")
	if len(blobs.puts) != 1 || blobs.puts[sha] != 1 {
		t.Fatalf("puts %v", blobs.puts)
	}
	got, err := blobs.Dir.Path(context.Background(), sha)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(got); string(b) != string(data) {
		t.Fatalf("blob holds %q", b)
	}
}
