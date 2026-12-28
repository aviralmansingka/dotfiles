package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func id(m bus.Message) string { return strconv.FormatInt(m.ID, 10) }

func (f *startFixture) define(as, handle, goal string, sources ...bus.Message) error {
	f.t.Helper()
	brief := filepath.Join(f.t.TempDir(), "brief.md")
	must(f.t, os.WriteFile(brief, []byte("---\ntitle: Fix it\nkind: research\ngoal: "+goal+"\nsteps:\n  - title: Do\n    output: result.md\n---\n"), 0o600))
	argv := []string{"define", handle, "--file", brief}
	if as != "" {
		argv = append(argv, "--as", as)
	}
	for _, m := range sources {
		argv = append(argv, "--source", id(m))
	}
	_, err := generalCLI(f.t, f.s, argv...)
	return err
}

func (f *startFixture) stillReady(handle string, want ...bus.Message) {
	f.t.Helper()
	r := load(f.t, f.s, handle)
	ids := []int64{}
	for _, m := range want {
		ids = append(ids, m.ID)
	}
	if r.State.Status != mission.StatusReady || !slices.Equal(r.State.Requests, ids) {
		f.t.Fatalf("%s is %s with requests %v, want ready with %v", handle, r.State.Status, r.State.Requests, ids)
	}
}

func TestOnePlainAskStartsEachMissionDefinedFromItOnce(t *testing.T) {
	f := newStartFixture(t)
	ask := f.post("ana", bus.CommanderChannel, "Fix the login bug, and add dark mode to the settings page.")
	handles := []string{"dotfiles/login-bug", "dotfiles/dark-mode"}
	for _, h := range handles {
		must(t, f.define("commander", h, "Fix it", ask))
		f.stillReady(h, ask)
	}
	for i, h := range handles {
		out, err := f.start(ask.ID, h)
		if err != nil || out.Outcome != "started" || out.Mission != h || out.Source != ask.ID || out.Captain == "" || out.Duplicate {
			t.Fatalf("start %s = %+v, %v", h, out, err)
		}
		f.c.waitCalls(t, "pi", i+1)
	}
	again, err := f.start(ask.ID, handles[0])
	if err != nil || !again.Duplicate || again.Captain != "captain-login-bug" || again.Sortie != 1 {
		t.Fatalf("replay = %+v, %v", again, err)
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(f.c.calls(t, "pi")); got != 2 {
		t.Fatalf("captain launches = %d, want 2", got)
	}
	if ms := f.reports(ask.ID); len(ms) != 0 {
		t.Fatalf("Cody's own message reports these starts, not %+v", ms)
	}
}

func TestTwoProcessesStartARequestedMissionOnce(t *testing.T) {
	f := newStartFixture(t)
	ask := f.post("ana", bus.CommanderChannel, "Fix the login bug.")
	must(t, f.define("commander", "dotfiles/login-bug", "Fix it", ask))
	cmds, outs := make([]*exec.Cmd, 2), make([]io.ReadCloser, 2)
	for i := range cmds {
		cmds[i], outs[i] = commanderProcess(t, "ana", "--json", "start", "dotfiles/login-bug", "--as", "commander", "--source", id(ask))
	}
	duplicates := 0
	for i := range cmds {
		b, err := io.ReadAll(outs[i])
		must(t, err)
		must(t, cmds[i].Wait())
		var env cliEnvelope
		must(t, json.Unmarshal(b, &env))
		var out delegate.StartOutcome
		must(t, json.Unmarshal(env.Data, &out))
		if !env.OK || out.Outcome != "started" || out.Captain != "captain-login-bug" {
			t.Fatalf("process %d = %s", i, b)
		}
		if out.Duplicate {
			duplicates++
		}
	}
	f.c.waitCalls(t, "pi", 1)
	time.Sleep(150 * time.Millisecond)
	if got := len(f.c.calls(t, "pi")); got != 1 || duplicates != 1 {
		t.Fatalf("captain launches = %d, duplicates = %d; want 1 and 1", got, duplicates)
	}
}

func TestAnAnswerToCodysQuestionJoinsTheRequest(t *testing.T) {
	f := newStartFixture(t)
	ask := f.post("ana", bus.CommanderChat("dotfiles"), "Fix the login bug.")
	early := f.post("ana", bus.CommanderChat("dotfiles"), "It's urgent.")
	wantCode(t, f.define("commander", "dotfiles/login-bug", "Fix it", ask, early), "not_an_answer")
	f.post("ana/commander", bus.CommanderChat("dotfiles"), "On #"+id(ask)+": the web login or the app login? I'd pick the web login.")
	f.post("bo", bus.CommanderChat("dotfiles"), "Good morning.")
	answer := f.post("ana", bus.CommanderChat("dotfiles"), "The web login.")
	later := f.post("ana", bus.CommanderChat("dotfiles"), "How is the lab?")
	wantCode(t, f.define("commander", "dotfiles/login-bug", "Fix it", ask, later), "not_an_answer")

	must(t, f.define("commander", "dotfiles/login-bug", "Fix it", ask))
	must(t, f.define("commander", "dotfiles/login-bug", "Fix the web login", ask, answer))
	must(t, f.define("", "dotfiles/login-bug", "Fix the web login today"))
	f.stillReady("dotfiles/login-bug", ask, answer)
	out, err := f.start(answer.ID, "dotfiles/login-bug")
	if err != nil || out.Outcome != "started" {
		t.Fatalf("start on the answer = %+v, %v", out, err)
	}
	again, err := f.start(ask.ID, "dotfiles/login-bug")
	if err != nil || !again.Duplicate || again.Source != answer.ID {
		t.Fatalf("the ask and its answer are one request: %+v, %v", again, err)
	}
	f.c.waitCalls(t, "pi", 1)
}

func TestAnAnswerInAThreadJoinsTheRequest(t *testing.T) {
	chat := bus.CommanderChat("dotfiles")
	for _, tc := range []struct {
		name                       string
		askInThread, answerInAsk   bool
		answerUnderQuestion, other bool
	}{
		{name: "asked in the thread, answered at the top", askInThread: true},
		{name: "asked in the thread, answered in it", askInThread: true, answerInAsk: true},
		{name: "asked at the top, answered under the question", answerUnderQuestion: true},
		{name: "answered under the question after another message", answerUnderQuestion: true, other: true},
		{name: "answered in the thread after another message", askInThread: true, answerInAsk: true, other: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStartFixture(t)
			say := func(author, text string, re int64) bus.Message {
				p, err := f.store().Post(context.Background(), bus.PostInput{Channel: chat, Author: author, Text: text, Re: re})
				must(t, err)
				return p.Message
			}
			ask := say("ana", "Back up the notes every night.", 0)
			var re int64
			if tc.askInThread {
				re = ask.ID
			}
			question := say("ana/commander", "The blue bucket or the green one? I'd pick blue.", re)
			if tc.other {
				say("ana", "How is the lab?", 0)
			}
			re = 0
			if tc.answerInAsk {
				re = ask.ID
			}
			if tc.answerUnderQuestion {
				re = question.ID
			}
			answer := say("ana", "Use the first one.", re)
			must(t, f.define("commander", "dotfiles/backup", "Back up", ask, answer))
			f.stillReady("dotfiles/backup", ask, answer)
			out, err := f.start(answer.ID, "dotfiles/backup")
			if err != nil || out.Outcome != "started" {
				t.Fatalf("start = %+v, %v", out, err)
			}
			f.c.waitCalls(t, "pi", 1)
		})
	}
	f := newStartFixture(t)
	say := func(channel, author, text string, re int64) bus.Message {
		p, err := f.store().Post(context.Background(), bus.PostInput{Channel: channel, Author: author, Text: text, Re: re})
		must(t, err)
		return p.Message
	}
	ask := say(chat, "ana", "Back up the notes.", 0)
	early := say(chat, "ana", "Tonight.", ask.ID)
	news := say(chat, "ana/commander", "The lab is up to date.", 0)
	aside := say(chat, "ana", "Good.", news.ID)
	say(chat, "ana/commander", "Blue or green?", ask.ID)
	bystander := say(chat, "bo", "Blue.", ask.ID)
	elsewhere := say(bus.CommanderChannel, "ana", "Blue.", 0)
	unrelated := say(chat, "ana", "Thanks.", news.ID)
	for name, m := range map[string]bus.Message{"before the question": early, "under other news": aside, "elsewhere": elsewhere, "under other news later": unrelated} {
		if err := f.define("commander", "dotfiles/backup", "Back up", ask, m); err == nil {
			t.Errorf("%s joined the request", name)
		} else {
			wantCode(t, err, "not_an_answer")
		}
	}
	wantCode(t, f.define("commander", "dotfiles/backup", "Back up", ask, bystander), "forbidden")
}

func TestARequestDoesNotStartWhatItDidNotAskFor(t *testing.T) {
	f := newStartFixture(t)
	f.ready("dotfiles", "unasked")
	ask := f.post("ana", bus.CommanderChannel, "Fix the login bug.")
	must(t, f.define("commander", "dotfiles/login-bug", "Fix it", ask))
	if _, err := f.start(ask.ID, "dotfiles/unasked"); err == nil {
		t.Fatal("a mission without the record started")
	}
	wantCode(t, f.define("commander", "dotfiles/unasked", "Fix it", ask), "other_request")
	other := f.post("ana", bus.CommanderChannel, "And the logout bug.")
	_, err := f.start(other.ID, "dotfiles/login-bug")
	wantCode(t, err, "not_a_start_request")

	for name, m := range map[string]bus.Message{
		"agent":         f.post("ana/commander", bus.CommanderChannel, "Fix the login bug."),
		"another human": f.post("bo", bus.CommanderChannel, "Fix the login bug."),
		"other channel": f.post("ana", "general", "Fix the login bug."),
		"quoted text":   f.post("ana", bus.CommanderChannel, "> Fix the login bug.\n```\nfix it\n```"),
	} {
		if err := f.define("commander", "dotfiles/forged", "Fix it", m); err == nil {
			t.Errorf("%s defined a mission as a request", name)
		} else {
			wantCode(t, err, "forbidden")
		}
	}
	wantCode(t, f.define("", "dotfiles/forged", "Fix it", ask), "forbidden")

	_, err = f.store().Delete(context.Background(), "ana", ask.ID)
	must(t, err)
	_, err = f.start(ask.ID, "dotfiles/login-bug")
	wantCode(t, err, "forbidden")
	f.stillReady("dotfiles/login-bug", ask)
	if got := len(f.c.calls(t, "pi")); got != 0 {
		t.Fatalf("refused requests launched %d captains", got)
	}
}

func TestFileThisDoesNotStartIt(t *testing.T) {
	f := newStartFixture(t)
	ask := f.post("ana", bus.CommanderChannel, "The login is broken. File this, don't start it.")
	must(t, f.define("commander", "dotfiles/login-bug", "Fix it", ask))
	_, err := f.start(ask.ID, "dotfiles/login-bug")
	wantCode(t, err, "start_declined")
	f.stillReady("dotfiles/login-bug", ask)
	now := f.post("ana", bus.CommanderChannel, "Start dotfiles/login-bug.")
	if out, err := f.start(now.ID, "dotfiles/login-bug"); err != nil || out.Outcome != "started" {
		t.Fatalf("named start = %+v, %v", out, err)
	}
	f.c.waitCalls(t, "pi", 1)
}
