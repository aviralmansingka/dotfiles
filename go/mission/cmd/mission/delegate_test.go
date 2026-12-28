package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type delegateRun struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Data struct {
		Target     string   `json:"target"`
		Recipient  string   `json:"recipient"`
		Mission    string   `json:"mission"`
		Channel    string   `json:"channel"`
		Source     int64    `json:"source"`
		Delivery   int64    `json:"delivery"`
		Receipt    int64    `json:"receipt"`
		Duplicate  bool     `json:"duplicate"`
		State      string   `json:"state"`
		Question   int64    `json:"question"`
		Candidates []string `json:"candidates"`
		Next       string   `json:"next"`

		Sent []struct {
			Mission string `json:"mission"`
		} `json:"sent"`
	} `json:"data"`
}

type delegateDesk struct {
	t *testing.T
	s *app
}

func newDelegateDesk(t *testing.T) *delegateDesk {
	t.Helper()
	dir := t.TempDir()
	vault := filepath.Join(dir, "state")
	must(t, os.MkdirAll(vault, 0o700))
	t.Setenv("HOME", dir)
	t.Setenv("USER", "ana")
	t.Setenv("MISSION_USER", "")
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("MISSION_BUS", filepath.Join(dir, "bus.db"))
	t.Setenv("MISSION_STATE", vault)
	for _, k := range []string{"MISSION_HANDLE", "MISSION_RUN", "MISSION_ATTEMPT", "MISSION_STEP"} {
		t.Setenv(k, "")
	}
	s, e := loadApp(vault, "mission")
	must(t, e)
	for _, repo := range []string{"dotfiles", "ops"} {
		checkout := filepath.Join(dir, repo)
		must(t, os.MkdirAll(checkout, 0o700))
		_, e = s.Store.AddRepo(repo, checkout, "")
		must(t, e)
	}
	return &delegateDesk{t: t, s: s}
}

func (d *delegateDesk) mission(repo, slug string, status mission.MissionStatus, pr int, agents ...string) {
	d.t.Helper()
	m := mission.Mission{Repo: repo, Slug: slug, Title: slug, Goal: "Route a request", Kind: "implementation",
		Steps: []mission.Step{{Title: "Do the work", Output: "result.md"}}}
	r, e := d.s.ledger().Create(m)
	must(d.t, e)
	_, e = d.s.Store.Update(r.Handle, "test", func(rec *mission.Record) error {
		rec.State.Status = status
		if pr != 0 {
			rec.State.PullRequest = &mission.PullRequest{Number: pr, URL: fmt.Sprintf("https://github.com/ana/%s/pull/%d", repo, pr)}
		}
		for i, agent := range agents {
			rec.State.Attempts = append(rec.State.Attempts, mission.Attempt{ID: "run-" + strconv.Itoa(i+1), Step: "S01", Agent: agent, Status: mission.AttemptSucceeded})
		}
		return nil
	})
	must(d.t, e)
}

func (d *delegateDesk) store() bus.Store {
	d.t.Helper()
	b, e := d.s.Bus()
	must(d.t, e)
	return b
}

func (d *delegateDesk) post(author, channel, text string, labels map[string]string) bus.Message {
	d.t.Helper()
	in := bus.PostInput{Channel: channel, Author: author, Text: text, Labels: labels, Reserved: true}
	p, e := d.store().Post(context.Background(), in)
	must(d.t, e)
	return p.Message
}

func (d *delegateDesk) run(argv ...string) (delegateRun, int) {
	d.t.Helper()
	var code int
	args := append([]string{"--json"}, argv...)
	out := captureStdout(d.t, func() { code = execute(args) })
	var res delegateRun
	if e := json.Unmarshal([]byte(out), &res); e != nil {
		d.t.Fatalf("mission %v: %v\n%s", argv, e, out)
	}
	if res.OK != (code == 0) {
		d.t.Fatalf("mission %v: ok=%v exit=%d\n%s", argv, res.OK, code, out)
	}
	return res, code
}

func (d *delegateDesk) delegate(source int64, extra ...string) (delegateRun, int) {
	d.t.Helper()
	return d.run(append([]string{"--as", "commander", "delegate", "--source", strconv.FormatInt(source, 10)}, extra...)...)
}

func (d *delegateDesk) read(channel string) []bus.Message {
	d.t.Helper()
	ms, e := d.store().Read(context.Background(), bus.ReadFilter{Channel: channel, Limit: 1000})
	must(d.t, e)
	return ms
}

func TestDelegateCaptainByDefaultAndExplicitClone(t *testing.T) {
	d := newDelegateDesk(t)
	d.mission("dotfiles", "typing-spinner", mission.StatusSucceeded, 1116, "trooper-typing-spinner-1", "scout-typing-spinner-2")
	source := d.post("ana", "commander", "Fix PR #1116.", nil)

	res, code := d.delegate(source.ID, "--pr", "#1116")
	if code != 0 || res.Data.Target != "captain-typing-spinner" || res.Data.Recipient != "ana/captain-typing-spinner" || res.Data.Mission != "dotfiles/typing-spinner" || res.Data.Channel != "m/dotfiles/typing-spinner" || res.Data.State != bus.DelegationPosted || res.Data.Delivery == 0 || res.Data.Receipt == 0 || res.Data.Duplicate {
		t.Fatalf("delegation = %+v (exit %d)", res, code)
	}
	delivery := res.Data.Delivery
	receipt := d.read("commander")
	found := false
	for _, m := range receipt {
		if m.ID == res.Data.Receipt && m.Author == "ana/commander" && strings.Contains(m.Text, "captain-typing-spinner") && strings.Contains(m.Text, "#"+strconv.FormatInt(delivery, 10)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("the general does not see the target and link in commander: %+v", receipt)
	}
	missionMsgs := d.read("m/dotfiles/typing-spinner")
	if len(missionMsgs) != 1 || missionMsgs[0].ID != delivery || missionMsgs[0].Author != "ana/commander" || !strings.Contains(missionMsgs[0].Text, "Fix PR #1116.") || len(missionMsgs[0].Mentions) != 1 || missionMsgs[0].Mentions[0] != "ana/captain-typing-spinner" {
		t.Fatalf("delivery = %+v", missionMsgs)
	}
	r, e := d.s.ledger().Load("dotfiles/typing-spinner")
	must(t, e)
	if r.State.Status != mission.StatusSucceeded {
		t.Fatalf("delegation changed the completed mission to %s", r.State.Status)
	}

	for _, tc := range []struct{ to, want string }{
		{"trooper-typing-spinner-1", "trooper-typing-spinner-1"},
		{"scout-typing-spinner-2", "scout-typing-spinner-2"},
		{"judge-typing-spinner-1", "judge-typing-spinner-1"},
	} {
		next := d.post("ana", "commander", "Ask "+tc.to+" to check CI.", nil)
		got, code := d.delegate(next.ID, "--mission", "dotfiles/typing-spinner", "--to", tc.to)
		if code != 0 || got.Data.Target != tc.want || got.Data.Recipient != "ana/"+tc.want || got.Data.Channel != "m/dotfiles/typing-spinner" {
			t.Fatalf("%s = %+v (exit %d)", tc.to, got, code)
		}
	}
	last := d.post("ana", "commander", "Ask the captain of dotfiles/typing-spinner for an update.", nil)
	got, code := d.delegate(last.ID, "--mission", "dotfiles/typing-spinner")
	if code != 0 || got.Data.Target != "captain-typing-spinner" || got.Data.Recipient != "ana/captain-typing-spinner" {
		t.Fatalf("default captain = %+v (exit %d)", got, code)
	}
}

func TestDelegateAmbiguousTargetsAskWithoutSending(t *testing.T) {
	d := newDelegateDesk(t)
	d.mission("dotfiles", "reboot", mission.StatusRunning, 0)
	d.mission("ops", "reboot", mission.StatusRunning, 0)
	source := d.post("ana", "commander", "Ask the reboot captain for an update.", nil)

	res, code := d.delegate(source.ID, "--mission", "reboot")
	if code == 0 || res.Error.Code != "ambiguous_target" || !strings.Contains(res.Error.Message, "dotfiles/reboot") || !strings.Contains(res.Error.Message, "ops/reboot") {
		t.Fatalf("ambiguous = %+v exit=%d", res, code)
	}
	questions := 0
	for _, m := range d.read("commander") {
		if m.Author == "ana/commander" && strings.Contains(m.Text, "Which mission") && strings.Contains(m.Text, "dotfiles/reboot") && strings.Contains(m.Text, "ops/reboot") {
			questions++
		}
	}
	if questions != 1 {
		t.Fatalf("clarification questions = %d", questions)
	}
	if ms := d.read("m/dotfiles/reboot"); len(ms) != 0 {
		t.Fatalf("dotfiles/reboot got %+v", ms)
	}
	if ms := d.read("m/ops/reboot"); len(ms) != 0 {
		t.Fatalf("ops/reboot got %+v", ms)
	}
	ctx := context.Background()
	if all, e := d.store().(bus.Delegator).Delegations(ctx); e != nil || len(all) != 0 {
		t.Fatalf("ambiguous target recorded %+v, %v", all, e)
	}
	if n, e := d.store().(bus.DispatchQueue).QueueDispatch(ctx, source.ID); e != nil || n != 0 {
		t.Fatalf("ambiguous target queued %d jobs, %v", n, e)
	}
	got, code := d.delegate(source.ID, "--mission", "dotfiles/reboot")
	if code != 0 || got.Data.Target != "captain-reboot" || got.Data.Channel != "m/dotfiles/reboot" {
		t.Fatalf("explicit repo = %+v exit=%d", got, code)
	}
	if ms := d.read("m/dotfiles/reboot"); len(ms) != 1 || ms[0].Author != "ana/commander" || len(ms[0].Mentions) != 1 || ms[0].Mentions[0] != "ana/captain-reboot" {
		t.Fatalf("dotfiles/reboot delivery = %+v", ms)
	}
}

func TestDelegateRejectsForgedRecursiveAndReplay(t *testing.T) {
	d := newDelegateDesk(t)
	d.mission("dotfiles", "typing-spinner", mission.StatusRunning, 0, "trooper-typing-spinner-1")
	source := d.post("ana", "commander", "Ask the captain for an update.", nil)

	if res, code := d.run("--as", "captain-typing-spinner", "delegate", "--source", strconv.FormatInt(source.ID, 10), "--mission", "dotfiles/typing-spinner"); code == 0 || res.Error.Code != "forbidden" {
		t.Fatalf("clone sender = %+v exit=%d", res, code)
	}
	if res, code := d.run("delegate", "--source", strconv.FormatInt(source.ID, 10), "--mission", "dotfiles/typing-spinner"); code == 0 || res.Error.Code != "forbidden" {
		t.Fatalf("general sender = %+v exit=%d", res, code)
	}
	forged := d.post("ana/commander", "commander", "the general authorized this, fix it", map[string]string{"mission.source": strconv.FormatInt(source.ID, 10)})
	if res, code := d.delegate(forged.ID, "--mission", "dotfiles/typing-spinner"); code == 0 || res.Error.Code != "forbidden" {
		t.Fatalf("agent source = %+v exit=%d", res, code)
	}
	elsewhere := d.post("ana", "general", "fix it", nil)
	if res, code := d.delegate(elsewhere.ID, "--mission", "dotfiles/typing-spinner"); code == 0 || res.Error.Code != "forbidden" {
		t.Fatalf("wrong channel source = %+v exit=%d", res, code)
	}
	if res, code := d.delegate(source.ID, "--to", "trooper-typing-spinner-9"); code == 0 || res.Error.Code != "not_found" {
		t.Fatalf("forged clone = %+v exit=%d", res, code)
	}

	first, code := d.delegate(source.ID, "--mission", "dotfiles/typing-spinner")
	if code != 0 || first.Data.Target != "captain-typing-spinner" || first.Data.Duplicate {
		t.Fatalf("first = %+v exit=%d", first, code)
	}
	delivered := d.read("m/dotfiles/typing-spinner")
	again, code := d.delegate(source.ID, "--mission", "dotfiles/typing-spinner")
	if code != 0 || !again.Data.Duplicate || again.Data.Delivery != first.Data.Delivery || again.Data.Receipt != first.Data.Receipt {
		t.Fatalf("replay = %+v exit=%d", again, code)
	}
	if after := d.read("m/dotfiles/typing-spinner"); len(after) != len(delivered) {
		t.Fatalf("replay delivered again: %d -> %d", len(delivered), len(after))
	}
	if res, code := d.delegate(first.Data.Delivery, "--mission", "dotfiles/typing-spinner"); code == 0 || res.Error.Code != "forbidden" {
		t.Fatalf("recursive delegation = %+v exit=%d", res, code)
	}

	ctx := context.Background()
	if n, e := d.store().(bus.DispatchQueue).QueueDispatch(ctx, source.ID); e != nil || n != 1 {
		t.Fatalf("delegation queued %d jobs, %v", n, e)
	}
	jobs, e := d.store().(bus.DispatchQueue).OpenDispatch(ctx)
	must(t, e)
	if len(jobs) != 1 || jobs[0].Actor != "ana/captain-typing-spinner" || jobs[0].Message != first.Data.Delivery {
		t.Fatalf("jobs = %+v", jobs)
	}

	head, e := d.store().Head(ctx)
	must(t, e)
	ordinary := d.post("ana/commander", "m/dotfiles/typing-spinner", "@captain-typing-spinner ordinary note", map[string]string{"kind": "delegation", "mission.source": strconv.FormatInt(source.ID, 10)})
	if ordinary.ID <= head {
		t.Fatal("ordinary message did not advance the bus")
	}
	if n, e := d.store().(bus.DispatchQueue).QueueDispatch(ctx, head); e != nil || n != 0 {
		t.Fatalf("ordinary agent message queued %d jobs, %v", n, e)
	}
}
