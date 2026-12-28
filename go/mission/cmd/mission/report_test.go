package main

import (
	"context"
	"strconv"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func TestOnlyTheCommanderPostsAReportAndOnce(t *testing.T) {
	d := newDelegateDesk(t)
	d.mission("dotfiles", "login", mission.StatusRunning, 0)
	ctx := context.Background()
	b := d.store()
	_, e := b.(bus.DispatchQueue).DispatchFloor(ctx)
	must(t, e)
	event := d.post("ana/captain-login", "m/dotfiles/login", "finished", map[string]string{"kind": "event"})
	_, e = b.(bus.Reporter).QueueReport(ctx, bus.ReportInput{Commander: "ana/commander", Event: bus.ReportSucceeded, Project: "dotfiles", Mission: "dotfiles/login", Title: "Login", Sender: event.Author, Message: event.ID})
	must(t, e)
	jobs, e := b.(bus.DispatchQueue).OpenDispatch(ctx)
	must(t, e)
	if len(jobs) != 1 || jobs[0].Report == 0 {
		t.Fatalf("jobs = %+v", jobs)
	}
	id := strconv.FormatInt(jobs[0].Report, 10)
	for _, as := range []string{"captain-login", "trooper-login-1"} {
		if res, code := d.run("--as", as, "report", id, "--text", "Login is done."); code == 0 || res.Error.Code != "forbidden" {
			t.Fatalf("%s may report: %+v", as, res)
		}
	}
	if res, code := d.run("--as", "commander", "report", id); code == 0 || res.Error.Code != "usage" {
		t.Fatalf("a report without text: %+v", res)
	}
	if res, code := d.run("--as", "commander", "report", id, "--text", "Too soon."); code == 0 {
		t.Fatalf("a report still collecting events was posted: %+v", res)
	}
	q := b.(bus.DispatchQueue)
	must(t, q.RetryDispatch(ctx, jobs[0].ID, time.Now(), ""))
	if taken, e := q.TakeDispatch(ctx, jobs[0].ID, time.Minute); e != nil || !taken {
		t.Fatalf("taken = %v, %v", taken, e)
	}
	_, e = b.(bus.Reporter).OpenReport(ctx, "ana/commander", jobs[0].Report)
	must(t, e)
	for range 2 {
		if res, code := d.run("--as", "commander", "report", id, "--text", "Login is done."); code != 0 {
			t.Fatalf("report: %+v", res)
		}
	}
	posts := d.read(bus.CommanderChat("dotfiles"))
	if len(posts) != 1 || posts[0].Author != "ana/commander" || posts[0].Re != 0 || posts[0].Text != "Login is done.\n\nm/dotfiles/login #"+strconv.FormatInt(event.ID, 10) {
		t.Fatalf("posts = %+v", posts)
	}
}
