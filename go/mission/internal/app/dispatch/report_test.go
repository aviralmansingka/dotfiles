package dispatch

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

const cody = "aviral/commander"

func (f *dispatchFixture) event(project, handle, kind string, more ...func(*bus.PostInput, *bus.ReportInput)) bus.Message {
	f.t.Helper()
	ctx := context.Background()
	_, slug, _ := strings.Cut(handle, "/")
	in := bus.PostInput{Channel: "m/" + handle, Author: "aviral/captain-" + slug, Text: handle + " " + kind, Labels: map[string]string{"kind": "event", "mission.event": kind}, Reserved: true}
	rep := bus.ReportInput{Commander: cody, Event: kind, Project: project, Mission: handle, Title: "Fix " + slug, Goal: "People can use " + slug}
	for _, change := range more {
		change(&in, &rep)
	}
	p, err := f.store.Post(ctx, in)
	must(f.t, err)
	rep.Sender, rep.Message = in.Author, p.Message.ID
	queued, err := f.store.QueueReport(ctx, rep)
	must(f.t, err)
	if !queued {
		f.t.Fatalf("%s of %s was not queued", kind, handle)
	}
	return p.Message
}

func (f *dispatchFixture) minutePasses() {
	f.t.Helper()
	jobs, err := f.store.OpenDispatch(context.Background())
	must(f.t, err)
	for _, j := range jobs {
		if j.Report != 0 {
			must(f.t, f.store.RetryDispatch(context.Background(), j.ID, time.Now(), j.Note))
		}
	}
}

func (f *dispatchFixture) reports() []bus.Message {
	f.t.Helper()
	ms, err := f.store.Read(context.Background(), bus.ReadFilter{Labels: map[string]string{"kind": bus.KindReport}, Limit: 100})
	must(f.t, err)
	for _, m := range ms {
		if e := bus.ReportedEvents(m)[0]; !strings.EqualFold(m.Channel, "comms/"+strings.Split(e.Mission, "/")[0]) {
			f.t.Fatalf("the report of %s is in %s", e.Mission, m.Channel)
		}
	}
	return ms
}

func question(in *bus.PostInput, rep *bus.ReportInput) {
	in.Channel = bus.CommanderChannel
	in.Text, rep.Detail = "@aviral Ship it?", "Ship it?"
	in.Labels = map[string]string{"kind": "decision", "mission.handle": rep.Mission, bus.OptionLabel(1): "Yes; today", bus.OptionLabel(2): "No", bus.LabelRecommend: "1"}
}

func TestDispatchReportsEventsOfOneMinuteTogether(t *testing.T) {
	f := newDispatchFixture(t, "commander", "captain-login")
	const pull = "https://github.com/acme/widgets/pull/7"
	done := f.event("Widgets", "widgets/login", bus.ReportSucceeded)
	opened := f.event("Widgets", "widgets/login", bus.ReportPullRequest, func(_ *bus.PostInput, rep *bus.ReportInput) { rep.PullRequest = pull })
	asked := f.event("Widgets", "widgets/search", bus.ReportQuestion, question)
	f.minutePasses()
	f.once()
	got := f.reports()
	if len(got) != 1 || got[0].Author != cody || got[0].Re != 0 || len(got[0].Mentions) != 0 {
		t.Fatalf("want one top-level report: %+v", got)
	}
	want := "pong from aviral/commander\n\n1. Yes: today (recommended)\n2. No\n\nm/widgets/login #" + itoa(done.ID) + " #" + itoa(opened.ID) + " · " + pull + "\nm/widgets/search #" + itoa(asked.ID) + " in commander"
	if got[0].Text != want {
		t.Fatalf("report:\n%s\nwant:\n%s", got[0].Text, want)
	}
	refs := []bus.ReportRef{{Event: bus.ReportSucceeded, Mission: "widgets/login", Message: done.ID}, {Event: bus.ReportPullRequest, Mission: "widgets/login", Message: opened.ID}, {Event: bus.ReportQuestion, Mission: "widgets/search", Message: asked.ID}}
	if events := bus.ReportedEvents(got[0]); !slices.Equal(events, refs) {
		t.Fatalf("labels name %+v, want %+v", events, refs)
	}
	for _, fact := range []string{"project Widgets", "Goal: People can use login", "Pull request: " + pull, "Details: Ship it?", "Options: Yes (today) [recommended]; No"} {
		if !strings.Contains(strings.Join(f.briefs(), ""), fact) {
			t.Fatalf("the brief lacks %q:\n%s", fact, f.briefs())
		}
	}
	if jobs := f.once(); len(jobs) != 0 || len(f.runs()) != 1 {
		t.Fatalf("a report woke somebody: %+v", jobs)
	}
	f.event("Widgets", "widgets/login", bus.ReportFailed)
	f.minutePasses()
	f.once()
	if n := len(f.reports()); n != 2 {
		t.Fatalf("%d reports after a later event, want 2", n)
	}
}

func TestAReportAndTheNextMessageShareOneSession(t *testing.T) {
	f := newDispatchFixture(t, "commander")
	f.event("Widgets", "widgets/login", bus.ReportSucceeded)
	f.minutePasses()
	f.once()
	f.say(bus.CommanderChat("Widgets"), "good, what is next?")
	f.once()
	runs := f.runs()
	if len(runs) != 2 || runs[0].flag("--session") == "" || runs[0].flag("--session") != runs[1].flag("--session") {
		t.Fatalf("runs = %+v", runs)
	}
	if said := runs[1].argv[len(runs[1].argv)-1]; !strings.Contains(said, "pong from aviral/commander") {
		t.Fatalf("the commander does not see their report: %s", said)
	}
}

func TestAReportTheCommanderCannotWriteIsPostedPlainly(t *testing.T) {
	f := newDispatchFixture(t, "commander")
	t.Setenv("FAKE_FAIL", "1")
	f.event("Widgets", "widgets/login", bus.ReportFailed, func(_ *bus.PostInput, rep *bus.ReportInput) { rep.Detail = "S02: the tests time out" })
	f.minutePasses()
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].State != "failed" || jobs[0].Tries != 3 || len(f.runs()) != 3 {
		t.Fatalf("jobs = %+v", jobs)
	}
	got := f.reports()
	if len(got) != 1 || !strings.HasPrefix(got[0].Text, "**widgets/login** failed and has no tries left. S02: the tests time out\n\nm/widgets/login #") {
		t.Fatalf("reports = %+v", got)
	}
	late, err := f.store.FileReport(context.Background(), cody, jobs[0].Report, "Login failed, sorry.")
	must(t, err)
	if !late.Duplicate || late.Message.ID != got[0].ID || len(f.reports()) != 1 {
		t.Fatalf("the late answer posted again: %+v", late)
	}
}

func TestEachProjectsCommanderTabWritesItsOwnReport(t *testing.T) {
	f := newDispatchFixture(t, "commander")
	tab := &fakeCody{tab: Tab{Spool: t.TempDir(), Session: "/s/commander.jsonl"}}
	letters := make(chan Letter, 4)
	tab.reads(t, letters)
	f.cody = tab
	f.event("Widgets", "widgets/login", bus.ReportSucceeded)
	f.event("Vault", "vault/notes", bus.ReportSucceeded)
	f.minutePasses()
	go func() {
		for l := range letters {
			f.store.FileReport(context.Background(), cody, l.Report, "From the tab: "+l.Message.Text+l.Context)
		}
	}()
	f.once()
	close(letters)
	got := f.reports()
	if len(got) != 2 || !strings.Contains(got[0].Text, "project Widgets") || strings.Contains(got[0].Text, "vault/notes") || !strings.Contains(got[1].Text, "project Vault") {
		t.Fatalf("reports = %+v", got)
	}
	if !slices.Equal(tab.channels, []string{"m/widgets/login", "m/vault/notes"}) || len(f.runs()) != 0 {
		t.Fatalf("hailed %v", tab.channels)
	}
	if !strings.Contains(got[0].Text, "mission --as commander report "+got[0].Labels[bus.LabelReport]+" --text TEXT") {
		t.Fatalf("the letter does not say how to send the report: %s", got[0].Text)
	}
}

func TestASilentCommanderTabLeavesThePlainReport(t *testing.T) {
	f := newDispatchFixture(t, "commander")
	f.cfg.Timeout = 200 * time.Millisecond
	tab := &fakeCody{tab: Tab{Spool: t.TempDir(), Session: "/s/commander.jsonl"}}
	letters := make(chan Letter, 4)
	tab.reads(t, letters)
	f.cody = tab
	f.event("Widgets", "widgets/login", bus.ReportSucceeded)
	f.minutePasses()
	f.once()
	if got := f.reports(); len(got) != 1 || len(letters) != 1 || !strings.HasPrefix(got[0].Text, "**widgets/login** finished.") {
		t.Fatalf("%d letters, reports = %+v", len(letters), got)
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
