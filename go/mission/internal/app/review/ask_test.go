package review

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func askFixture(t *testing.T) (*testApp, string, mission.Claim) {
	t.Helper()
	t.Setenv("USER", "ask-test")
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	for _, key := range []string{"MISSION_HANDLE", "MISSION_RUN", "MISSION_ATTEMPT", "MISSION_STEP", "MISSION_ACTOR"} {
		t.Setenv(key, "")
	}
	s, h := fixture(t)
	return s, h, claimTest(t, s, h)
}

func TestAskImportRetriesWithoutDuplicates(t *testing.T) {
	s, h, claim := askFixture(t)
	dir, err := s.dir(h)
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0700))
	old := Ask{ID: "old", Handle: h, Step: "S01", Attempt: claim.Attempt.ID, Text: "Which legacy branch?", Kind: "question"}
	data, err := json.Marshal(old)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "asks", "a.json"), data, 0600))
	bad := filepath.Join(dir, "asks", "b.json")
	must(t, os.WriteFile(bad, []byte("{"), 0600))
	_, err = s.asks.Asks(h)
	wantCode(t, err, "invalid_ask")
	if _, err := os.Stat(filepath.Join(dir, ".asks-imported")); !os.IsNotExist(err) {
		t.Fatalf("failed import left marker: %v", err)
	}
	must(t, os.Remove(bad))
	list, err := s.asks.Asks(h)
	must(t, err)
	if len(list.Pending) != 1 {
		t.Fatalf("retry duplicated legacy ask: %+v", list)
	}
	list, err = s.asks.Asks(h)
	must(t, err)
	if len(list.Pending) != 1 {
		t.Fatalf("marker did not prevent import: %+v", list)
	}
	got, err := ledger.BoundedFile(filepath.Join(dir, "asks", "a.json"), 1<<20)
	must(t, err)
	if string(got) != string(data) {
		t.Fatal("import rewrote legacy file")
	}
}

func TestAskImportRefusesUnsafeFiles(t *testing.T) {
	for _, unsafe := range []string{"symlink", "oversize"} {
		t.Run(unsafe, func(t *testing.T) {
			s, h, _ := askFixture(t)
			dir, err := s.dir(h)
			must(t, err)
			must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0700))
			path := filepath.Join(dir, "asks", "unsafe.json")
			if unsafe == "symlink" {
				outside := filepath.Join(t.TempDir(), "outside.json")
				must(t, os.WriteFile(outside, []byte(`{"text":"outside"}`), 0600))
				must(t, os.Symlink(outside, path))
			} else {
				must(t, os.WriteFile(path, []byte(strings.Repeat("x", (1<<20)+1)), 0600))
			}
			if _, err := s.asks.Asks(h); err == nil {
				t.Fatal("unsafe ask imported")
			}
		})
	}
}

func TestCaptainBriefNamesTheAskChannel(t *testing.T) {
	s, h, _ := askFixture(t)
	r, err := s.Load(h)
	must(t, err)
	brief := sortie.CaptainOrders(r)
	for _, want := range []string{"mission ask " + h, "<full briefing>", "what you tried, and the decision you need", "it is the record", "ask_user_question", "never treat an unanswered menu as sent", "Then stop"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("captain brief does not say %q:\n%s", want, brief)
		}
	}
}

func TestAskDeliveredImportDoesNotNotifyCommander(t *testing.T) {
	s, h, claim := askFixture(t)
	dir, err := s.dir(h)
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0700))
	data, err := json.Marshal(Ask{Handle: h, Step: "S01", Attempt: claim.Attempt.ID, Text: "Already delivered", DeliveredAt: "2026-12-11T03:00:00Z", DeliveredTo: "commander-session"})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "asks", "old.json"), data, 0600))
	b, err := s.Bus()
	must(t, err)
	r, err := s.Load(h)
	must(t, err)
	must(t, b.Follow(context.Background(), "ask-test/commander", bus.FollowTarget{Thread: r.State.Steps["S01"].ThreadID}))
	list, err := s.asks.Asks(h)
	must(t, err)
	if len(list.Delivered) != 1 || len(list.Pending) != 0 || len(list.Delivered[0].Mentions) != 0 {
		t.Fatalf("delivered import became a new ask: %+v", list)
	}
	entries, err := b.Inbox(context.Background(), bus.InboxQuery{Actor: "ask-test/commander", UnreadOnly: true})
	must(t, err)
	if len(entries) != 0 {
		t.Fatalf("delivered import notified commander again: %+v", entries)
	}
}

func TestOnlyAQuestionForTheGeneralIsReported(t *testing.T) {
	for to, want := range map[string]int{"commander": 1, "general": 1, "captain": 0} {
		t.Run(to, func(t *testing.T) {
			s, h, claim := askFixture(t)
			ctx := context.Background()
			b, err := s.Bus()
			must(t, err)
			_, err = b.(bus.DispatchQueue).DispatchFloor(ctx)
			must(t, err)
			in := AskInput{Step: "S01", Attempt: claim.Attempt.ID, Author: "ask-test/trooper-test-mission-1", To: to, Text: "Which branch?", IdempotencyKey: "k-" + to}
			var asked int64
			for range 2 {
				got, err := s.asks.Ask(h, in)
				must(t, err)
				asked = got.Message.ID
			}
			jobs, err := b.(bus.DispatchQueue).OpenDispatch(ctx)
			must(t, err)
			reports := 0
			for _, j := range jobs {
				if j.Report == 0 {
					continue
				}
				reports++
				if r, err := b.(bus.Reporter).OpenReport(ctx, j.Actor, j.Report); err != nil || len(r.Events) != 1 || r.Events[0].Event != bus.ReportQuestion || r.Events[0].Message != asked || r.Events[0].Detail != "Which branch?" {
					t.Fatalf("report = %+v, %v", r, err)
				}
			}
			if reports != want {
				t.Fatalf("%d reports, want %d", reports, want)
			}
		})
	}
}
