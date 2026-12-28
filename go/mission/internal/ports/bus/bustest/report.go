package bustest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func RunReports(t *testing.T, s bus.Store, q bus.DispatchQueue, r, other bus.Reporter) {
	ctx := context.Background()
	const cody = "ana/commander"
	for _, a := range []string{cody, "ana/captain-x", "bo/commander"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	event := func(text string) bus.Message {
		t.Helper()
		return post(t, s, bus.PostInput{Channel: "m/dotfiles/x", Author: "ana/captain-x", Text: text, Reserved: true,
			Labels: map[string]string{"kind": "event", "mission.event": bus.ReportSucceeded}})
	}
	input := func(m bus.Message, kind, project string) bus.ReportInput {
		return bus.ReportInput{Commander: cody, Sender: m.Author, Message: m.ID, Event: kind, Project: project, Mission: "dotfiles/x", Title: "Fix X", Goal: "X works"}
	}
	jobs := func() (out []bus.DispatchJob) {
		t.Helper()
		for _, j := range ok(q.OpenDispatch(ctx)).get(t) {
			if j.Report != 0 {
				out = append(out, j)
			}
		}
		return out
	}
	chat := func() (out []bus.Message) {
		t.Helper()
		for _, m := range ok(s.Read(ctx, bus.ReadFilter{Channel: bus.CommanderChat("dotfiles"), Limit: 1000})).get(t) {
			if m.Labels["kind"] == bus.KindReport {
				out = append(out, m)
			}
		}
		return out
	}

	early := event("before any dispatcher ran")
	if ok(r.QueueReport(ctx, input(early, bus.ReportSucceeded, "dotfiles"))).get(t) {
		t.Fatal("an event from before the first run was queued")
	}
	floor := ok(q.DispatchFloor(ctx)).get(t)
	if ok(r.QueueReport(ctx, input(early, bus.ReportSucceeded, "dotfiles"))).get(t) || len(jobs()) != 0 {
		t.Fatal("a replay queued an event from before the first run")
	}

	first := event("succeeded")
	in := input(first, bus.ReportSucceeded, "dotfiles")
	if !ok(r.QueueReport(ctx, in)).get(t) || ok(r.QueueReport(ctx, in)).get(t) || ok(other.QueueReport(ctx, in)).get(t) {
		t.Fatal("one event must queue once")
	}
	raced := event("raced")
	won := make(chan bool)
	for _, side := range []bus.Reporter{r, other} {
		go func() {
			queued, err := side.QueueReport(ctx, input(raced, bus.ReportPullRequest, "dotfiles"))
			if err != nil {
				t.Error(err)
			}
			won <- queued
		}()
	}
	if a, b := <-won, <-won; a == b {
		t.Fatalf("two processes queued one event: %v, %v", a, b)
	}
	forged := event("succeeded")
	ok(q.QueueDispatch(ctx, floor)).get(t)
	open := jobs()
	if len(open) != 2 || open[0].Actor != cody || open[0].Thread != 0 || open[0].Message != first.ID || open[0].Channel != "m/dotfiles/x" || open[0].Ready || open[1].Message != raced.ID {
		t.Fatalf("jobs = %+v", open)
	}
	if n := ok(bus.CountDispatch(ctx, q, nil)).get(t); n != 2 {
		t.Fatalf("a post without a record (#%d) queued a job: %d open", forged.ID, n)
	}

	person := post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "succeeded"})
	for name, bad := range map[string]bus.ReportInput{
		"another user's commander": {Commander: "bo/commander", Sender: first.Author, Message: forged.ID, Event: bus.ReportSucceeded, Project: "p", Mission: "dotfiles/x"},
		"not a commander":          {Commander: "ana/captain-x", Sender: first.Author, Message: forged.ID, Event: bus.ReportSucceeded, Project: "p", Mission: "dotfiles/x"},
		"another sender":           {Commander: cody, Sender: "ana/captain-y", Message: forged.ID, Event: bus.ReportSucceeded, Project: "p", Mission: "dotfiles/x"},
		"a person's post":          {Commander: cody, Sender: "ana", Message: person.ID, Event: bus.ReportSucceeded, Project: "p", Mission: "dotfiles/x"},
	} {
		if _, err := r.QueueReport(ctx, bad); !errors.Is(err, bus.ErrForbidden) {
			t.Errorf("%s: err = %v, want ErrForbidden", name, err)
		}
	}
	if _, err := r.QueueReport(ctx, input(forged, "parked", "dotfiles")); !errors.Is(err, bus.ErrInvalid) {
		t.Errorf("an event nobody reports: err = %v", err)
	}

	ask := post(t, s, bus.PostInput{Channel: bus.CommanderChat("dotfiles"), Author: "ana", Text: "what's running?"})
	ok(q.QueueDispatch(ctx, floor)).get(t)
	talk := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, nil)).get(t)
	if len(talk) != 1 || talk[0].Message != ask.ID {
		t.Fatalf("claimed %+v; a waiting report must not hold up the general", talk)
	}
	noErr(t, q.RetryDispatch(ctx, open[0].ID, time.Now().Add(-time.Second), ""))
	if got := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, nil)).get(t); len(got) != 0 {
		t.Fatalf("claimed %+v while the commander still answers", got)
	}
	noErr(t, q.EndDispatch(ctx, talk[0].ID, "done", ""))

	elsewhere := event("asks")
	ok(r.QueueReport(ctx, input(elsewhere, bus.ReportQuestion, "vault"))).get(t)
	if _, err := r.FileReport(ctx, cody, open[0].Report, "too early"); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("filed a report that is still collecting: %v", err)
	}
	taken := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, nil)).get(t)
	if len(taken) != 1 || taken[0].Report != open[0].Report {
		t.Fatalf("claimed %+v", taken)
	}
	rep := ok(r.OpenReport(ctx, cody, taken[0].Report)).get(t)
	if rep.ID != taken[0].Report || rep.Project != "dotfiles" || rep.State != bus.ReportWaiting || len(rep.Events) != 2 ||
		rep.Events[0].Post.Text != "succeeded" || rep.Events[0].Goal != "X works" || rep.Events[1].Event != bus.ReportPullRequest {
		t.Fatalf("report = %+v", rep)
	}
	if left := jobs(); len(left) != 2 || left[0].State != "running" || left[1].Message != elsewhere.ID {
		t.Fatalf("after grouping, jobs = %+v", left)
	}
	if _, err := r.OpenReport(ctx, "bo/commander", rep.ID); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("another commander opened the report: %v", err)
	}
	noErr(t, r.HandReport(ctx, cody, rep.ID, time.Now().Add(time.Hour)))
	if left := jobs(); left[0].State != "queued" || left[0].Ready {
		t.Fatalf("handed over, jobs = %+v", left)
	}
	late := event("succeeded again")
	ok(r.QueueReport(ctx, input(late, bus.ReportFailed, "dotfiles"))).get(t)
	if again := ok(r.OpenReport(ctx, cody, rep.ID)).get(t); again.State != bus.ReportHanded || len(again.Events) != 2 {
		t.Fatalf("a handed report changed: %+v", again)
	}

	filed := ok(r.FileReport(ctx, cody, rep.ID, "X is done.")).get(t)
	m := filed.Message
	if filed.Duplicate || m.Channel != bus.CommanderChat("dotfiles") || m.Re != 0 || m.Author != cody || !strings.HasPrefix(m.Text, "X is done.\n\n") || !strings.Contains(m.Text, "m/dotfiles/x #"+itoa(first.ID)+" #"+itoa(raced.ID)) {
		t.Fatalf("filed = %+v", filed)
	}
	want := []bus.ReportRef{{Event: bus.ReportSucceeded, Mission: "dotfiles/x", Message: first.ID}, {Event: bus.ReportPullRequest, Mission: "dotfiles/x", Message: raced.ID}}
	if got := bus.ReportedEvents(m); !slices.Equal(got, want) {
		t.Fatalf("reported events = %+v, want %+v", got, want)
	}
	if again := ok(other.FileReport(ctx, cody, rep.ID, "")).get(t); !again.Duplicate || again.Message.ID != m.ID || len(chat()) != 1 {
		t.Fatalf("filed twice: %+v", again)
	}
	noErr(t, r.HandReport(ctx, cody, rep.ID, time.Now()))
	if left := jobs(); len(left) != 2 || left[0].Message != elsewhere.ID || left[1].Message != late.ID {
		t.Fatalf("after filing, jobs = %+v", left)
	}
	if n := ok(q.QueueDispatch(ctx, floor)).get(t); n != 0 {
		t.Fatalf("a report woke %d agents", n)
	}
	second := ok(r.OpenReport(ctx, cody, jobs()[1].Report)).get(t)
	if len(second.Events) != 1 || second.Events[0].Message != late.ID {
		t.Fatalf("a later event joined the filed report: %+v", second)
	}
}
