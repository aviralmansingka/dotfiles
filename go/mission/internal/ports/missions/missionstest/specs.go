package missionstest

import (
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/specmd"
)

type Desk interface {
	Edit(t mission.Ticket, key, title, body string) error
	Close(t mission.Ticket, key, reason string) error
	Comment(t mission.Ticket, key, author, body string) error
	AddItem(t mission.Ticket, title, body string) error
	Open(title, body string) mission.Ticket
}

type Tracker struct {
	Specs  missions.Specs
	Desk   Desk
	Count  func() int
	Notes  func(t mission.Ticket, key string) []string
	Clock  func() time.Time
	Person string
}

type SpecsFactory func(t *testing.T) Tracker

func SmokeSpec() missions.Spec {
	r := HarnessSmoke()
	return missions.Spec{Handle: r.Handle, Mission: r.Mission}
}

func RunSpecs(t *testing.T, f SpecsFactory) {
	t.Run("PublishCreatesOnceAndAdoptsOnRetry", func(t *testing.T) {
		tr := f(t)
		first := publish(t, tr, SmokeSpec(), nil)
		n := tr.Count()
		if n != 6 || first.ID == "" || first.URL == "" || first.BlockHash != specmd.Hash(SmokeSpec().Mission) {
			t.Fatalf("ticket %+v with %d issues", first, n)
		}
		again := publish(t, tr, SmokeSpec(), nil)
		if again != first || tr.Count() != n {
			t.Fatalf("retry made %+v and %d issues", again, tr.Count())
		}
		if third := publish(t, tr, SmokeSpec(), &first); third != first || tr.Count() != n {
			t.Fatalf("republish made %+v and %d issues", third, tr.Count())
		}
	})
	t.Run("FetchReturnsThePublishedSpec", func(t *testing.T) {
		tr := f(t)
		s := SmokeSpec()
		tk := publish(t, tr, s, nil)
		snap := fetch(t, tr, tk, time.Time{})
		sameSpec(t, snap.Spec, s)
		if keys := itemKeys(snap); keys != ",S01,S02,C01,S03,S04" {
			t.Fatalf("items in order %q", keys)
		}
		for _, it := range snap.Items {
			if it.Ref == "" || it.URL == "" || it.Closed {
				t.Fatalf("item %+v", it)
			}
		}
	})
	t.Run("RepublishRewritesReordersAndRemoves", func(t *testing.T) {
		tr := f(t)
		s := SmokeSpec()
		tk := publish(t, tr, s, nil)
		next := SmokeSpec()
		m := &next.Mission
		m.Goal = "Prove every harness can run a step"
		m.Steps[1].Title = "Claim, heartbeat and release a step"
		m.Steps = append(m.Steps[:3], mission.Step{ID: "S05", Title: "Tidy up", Checks: []string{"nonempty-artifact"}})
		m.Steps[0], m.Steps[2] = m.Steps[2], m.Steps[0]
		m.Checkpoints[0].After = "S05"
		publish(t, tr, next, &tk)
		snap := fetch(t, tr, tk, time.Time{})
		sameSpec(t, snap.Spec, next)
		if keys := itemKeys(snap); !strings.HasPrefix(keys, ",S03,S02,S01,S05,C01") {
			t.Fatalf("items in order %q", keys)
		}
		removed, ok := snap.Item("S04")
		if !ok || !removed.Closed || removed.Reason != missions.NotPlanned {
			t.Fatalf("removed step = %+v", removed)
		}
		publish(t, tr, s, &tk)
		snap = fetch(t, tr, tk, time.Time{})
		sameSpec(t, snap.Spec, s)
		if back, _ := snap.Item("S04"); back.Closed {
			t.Fatalf("restored step stays closed: %+v", back)
		}
	})
	t.Run("ProjectSetsStateAndUpsertsNotes", func(t *testing.T) {
		tr := f(t)
		tk := publish(t, tr, SmokeSpec(), nil)
		before := tr.Clock()
		v := missions.View{
			Items: []missions.ItemView{
				{Key: "", State: "running"},
				{Key: "S01", State: "passed", Closed: true, Reason: missions.Completed},
				{Key: "C01", State: "pending", Assign: true},
			},
			Notes: []missions.Note{
				{Item: "", Key: "status", Body: "**running** · sortie 1"},
				{Item: "S01", Key: "attempt run-1", Body: "**run-1** · succeeded"},
			},
		}
		project(t, tr, tk, v)
		v.Notes[0].Body = "**waiting** · sortie 1"
		project(t, tr, tk, v)
		project(t, tr, tk, v)
		snap := fetch(t, tr, tk, before)
		if len(snap.Comments) != 0 {
			t.Fatalf("notes reported as comments: %+v", snap.Comments)
		}
		top, s01notes := tr.Notes(tk, ""), tr.Notes(tk, "S01")
		if len(top) != 1 || !strings.Contains(top[0], "**waiting** · sortie 1") || len(s01notes) != 1 || !strings.Contains(s01notes[0], "**run-1** · succeeded") {
			t.Fatalf("notes: mission %q, S01 %q", top, s01notes)
		}
		s01, _ := snap.Item("S01")
		c01, _ := snap.Item("C01")
		parent, _ := snap.Item("")
		if !s01.Closed || s01.Reason != missions.Completed || s01.State != "passed" || c01.Closed || c01.State != "pending" || parent.State != "running" {
			t.Fatalf("items %+v", snap.Items)
		}
		if tr.Person != "" && !c01.Assigned {
			t.Fatalf("pending checkpoint is not assigned: %+v", c01)
		}
		sameSpec(t, snap.Spec, SmokeSpec())
		v.Items[1] = missions.ItemView{Key: "S01", State: "needs_changes"}
		project(t, tr, tk, v)
		if s01, _ := fetch(t, tr, tk, time.Time{}).Item("S01"); s01.Closed || s01.State != "needs_changes" {
			t.Fatalf("reopened step = %+v", s01)
		}
	})
	t.Run("HumanEditsCommentsAndClosesAreVisible", func(t *testing.T) {
		tr := f(t)
		tk := publish(t, tr, SmokeSpec(), nil)
		project(t, tr, tk, missions.View{Notes: []missions.Note{{Item: "", Key: "status", Body: "running"}}})
		since := tr.Clock()
		if err := tr.Desk.Edit(tk, "S03", "", "Drive two steps through codex.\n\n## Acceptance\nBoth pass.\n\n## Checks\n- `nonempty-artifact`\n"); err != nil {
			t.Fatal(err)
		}
		if err := tr.Desk.Comment(tk, "C01", "aviralmansingka", "/accept looks right"); err != nil {
			t.Fatal(err)
		}
		if err := tr.Desk.Close(tk, "C01", missions.Completed); err != nil {
			t.Fatal(err)
		}
		if err := tr.Desk.AddItem(tk, "Write the retro", "List what broke."); err != nil {
			t.Fatal(err)
		}
		changed, err := tr.Specs.Changed(ctx(), since)
		if err != nil || !slices.Contains(changed, tk.ID) {
			t.Fatalf("changed = %v, %v", changed, err)
		}
		snap := fetch(t, tr, tk, since)
		st := snap.Spec.Mission.Steps
		if len(st) != 5 || st[2].Instructions != "Drive two steps through codex." || st[2].Acceptance != "Both pass." ||
			st[4].ID != "" || st[4].Title != "Write the retro" || st[4].Instructions != "List what broke." {
			t.Fatalf("steps = %+v", st)
		}
		if len(snap.Comments) != 1 || snap.Comments[0].Item != "C01" || snap.Comments[0].Author != "aviralmansingka" ||
			snap.Comments[0].Body != "/accept looks right" || snap.Comments[0].ID == "" {
			t.Fatalf("comments = %+v", snap.Comments)
		}
		if c01, _ := snap.Item("C01"); !c01.Closed || c01.Reason != missions.Completed {
			t.Fatalf("closed checkpoint = %+v", c01)
		}
		next := withIdentity(snap.Spec, SmokeSpec())
		next.Mission.Steps[4].ID = "S05"
		count := tr.Count()
		publish(t, tr, next, &tk)
		if tr.Count() != count {
			t.Fatalf("adopting the hand-added item made %d issues, want %d", tr.Count(), count)
		}
		sameSpec(t, fetch(t, tr, tk, time.Time{}).Spec, next)
		later := tr.Clock()
		if snap := fetch(t, tr, tk, later); len(snap.Comments) != 0 {
			t.Fatalf("old comments came back: %+v", snap.Comments)
		}
	})
	t.Run("AHandWrittenIssueIsAMissionWithoutBeingRewritten", func(t *testing.T) {
		tr := f(t)
		tk := tr.Desk.Open("Fix the login page", "It loops on Safari.\n\nSeen since Monday.")
		closed := tr.Desk.Open("Old news", "Done.")
		if err := tr.Desk.Close(closed, "", missions.Completed); err != nil {
			t.Fatal(err)
		}
		open, err := tr.Specs.Open(ctx())
		if err != nil || !slices.Equal(open, []string{tk.ID}) {
			t.Fatalf("open = %v, %v", open, err)
		}
		snap := fetch(t, tr, tk, time.Time{})
		m := snap.Spec.Mission
		if snap.Name == "" || m.Title != "Fix the login page" || m.Goal != "It loops on Safari." || m.Body != "Seen since Monday." || len(m.Steps) != 0 {
			t.Fatalf("snapshot %+v", snap)
		}
		top, _ := snap.Item("")
		if top.URL != tk.URL {
			t.Fatalf("url %q, want %q", top.URL, tk.URL)
		}
		m.Repo, m.Slug, m.ID, m.Kind = "sandbox", "fix-login", "mission-hand", "research"
		m.Steps = []mission.Step{specmd.WholeStep()}
		s := missions.Spec{Handle: "sandbox/fix-login", Mission: m}
		count := tr.Count()
		if again := publish(t, tr, s, &tk); again.ID != tk.ID || !again.Adopted || tr.Count() != count {
			t.Fatalf("publish made %+v and %d issues, want %d", again, tr.Count(), count)
		}
		if got := fetch(t, tr, tk, time.Time{}).Spec.Mission; got.Goal != m.Goal || got.Body != m.Body || len(got.Steps) != 0 {
			t.Fatalf("publish rewrote the issue: %+v", got)
		}
	})
	t.Run("ProjectLeavesHumanTextAlone", func(t *testing.T) {
		tr := f(t)
		tk := publish(t, tr, SmokeSpec(), nil)
		if err := tr.Desk.Edit(tk, "", "", "## Goal\nA goal in the owner's words\n"); err != nil {
			t.Fatal(err)
		}
		project(t, tr, tk, missions.View{Items: []missions.ItemView{{Key: "", State: "waiting"}, {Key: "S02", State: "running"}},
			Notes: []missions.Note{{Item: "S02", Key: "attempt run-2", Body: "running"}}})
		if g := fetch(t, tr, tk, time.Time{}).Spec.Mission.Goal; g != "A goal in the owner's words" {
			t.Fatalf("goal = %q", g)
		}
	})
}

func publish(t *testing.T, tr Tracker, s missions.Spec, tk *mission.Ticket) mission.Ticket {
	t.Helper()
	out, err := tr.Specs.Publish(ctx(), s, tk)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func fetch(t *testing.T, tr Tracker, tk mission.Ticket, since time.Time) missions.Snapshot {
	t.Helper()
	snap, err := tr.Specs.Fetch(ctx(), tk, since)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func project(t *testing.T, tr Tracker, tk mission.Ticket, v missions.View) {
	t.Helper()
	if err := tr.Specs.Project(ctx(), tk, v); err != nil {
		t.Fatal(err)
	}
}

func sameSpec(t *testing.T, got, want missions.Spec) {
	t.Helper()
	g, w := got.Mission, want.Mission
	if got.Handle != "" && (got.Handle != want.Handle || g.ID != w.ID || g.Created != w.Created || g.Schema != w.Schema || g.Repo != w.Repo || g.Slug != w.Slug) {
		t.Fatalf("identity: got %+v, want %+v", g, w)
	}
	if specmd.Hash(g) != specmd.Hash(w) {
		t.Fatalf("spec differs:\n got %+v\nwant %+v", g, w)
	}
}

func withIdentity(s, from missions.Spec) missions.Spec {
	m, f := &s.Mission, from.Mission
	s.Handle = from.Handle
	m.ID, m.Created, m.Schema, m.Repo, m.Slug = f.ID, f.Created, f.Schema, f.Repo, f.Slug
	return s
}

func itemKeys(s missions.Snapshot) string {
	var keys []string
	for _, it := range s.Items {
		keys = append(keys, it.Key)
	}
	return strings.Join(keys, ",")
}

func RunLive(t *testing.T, s missions.Specs, id string) {
	spec := SmokeSpec()
	spec.Handle = "scratch/live-" + id
	spec.Mission.Repo, spec.Mission.Slug, spec.Mission.ID = "scratch", "live-"+id, "mission-live-"+id
	spec.Mission.Title = "Mission live test " + id
	tk, err := s.Publish(ctx(), spec, nil)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	t.Logf("published %s", tk.URL)
	snap, err := s.Fetch(ctx(), tk, time.Time{})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	sameSpec(t, withIdentity(snap.Spec, spec), spec)
	if keys := itemKeys(snap); keys != ",S01,S02,C01,S03,S04" {
		t.Fatalf("items in order %q", keys)
	}
	v := missions.View{
		Items: []missions.ItemView{{Key: "", State: "canceled", Closed: true, Reason: missions.NotPlanned}, {Key: "S01", State: "passed", Closed: true, Reason: missions.Completed}, {Key: "C01", State: "pending", Assign: true}},
		Notes: []missions.Note{{Item: "", Key: "status", Body: "**canceled** · live test"}},
	}
	if err := s.Project(ctx(), tk, v); err != nil {
		t.Fatalf("project: %v", err)
	}
	if err := s.Project(ctx(), tk, v); err != nil {
		t.Fatalf("second project: %v", err)
	}
	snap, err = s.Fetch(ctx(), tk, time.Time{})
	if err != nil {
		t.Fatalf("fetch after project: %v", err)
	}
	top, _ := snap.Item("")
	s01, _ := snap.Item("S01")
	if !top.Closed || top.Reason != missions.NotPlanned || !s01.Closed || s01.Reason != missions.Completed || s01.State != "passed" {
		t.Fatalf("projected items %+v", snap.Items)
	}
}
