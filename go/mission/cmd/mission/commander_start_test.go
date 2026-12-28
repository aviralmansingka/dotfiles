package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type startFixture struct {
	t *testing.T
	c *crew
	s *app
	h string
}

func newStartFixture(t *testing.T) *startFixture {
	t.Helper()
	c := stubCrew(t)
	c.inRex(t)
	s, h := crewMission(t)
	t.Setenv("USER", "ana")
	t.Setenv("MISSION_USER", "")
	return &startFixture{t: t, c: c, s: s, h: h}
}

func (f *startFixture) store() bus.Store {
	f.t.Helper()
	b, err := f.s.Bus()
	must(f.t, err)
	return b
}

func (f *startFixture) post(author, channel, text string) bus.Message {
	f.t.Helper()
	p, err := f.store().Post(context.Background(), bus.PostInput{Channel: channel, Author: author, Text: text})
	must(f.t, err)
	return p.Message
}

func (f *startFixture) start(source int64, target string, extra ...string) (delegate.StartOutcome, error) {
	f.t.Helper()
	argv := []string{"start"}
	if target != "" {
		argv = append(argv, target)
	}
	argv = append(argv, "--as", "commander", "--source", strconv.FormatInt(source, 10))
	argv = append(argv, extra...)
	v, err := generalCLI(f.t, f.s, argv...)
	out, _ := v.(delegate.StartOutcome)
	return out, err
}

func (f *startFixture) reports(source int64) []bus.Message {
	f.t.Helper()
	ms, err := f.store().Read(context.Background(), bus.ReadFilter{Channel: bus.CommanderChannel, Limit: 1000})
	must(f.t, err)
	var out []bus.Message
	for _, m := range ms {
		if m.Labels["kind"] == "commander-start" && m.Labels["start.source"] == strconv.FormatInt(source, 10) {
			out = append(out, m)
		}
	}
	return out
}

func (f *startFixture) clarifies(source int64) []bus.Message {
	f.t.Helper()
	ms, err := f.store().Read(context.Background(), bus.ReadFilter{Channel: bus.CommanderChannel, Limit: 1000})
	must(f.t, err)
	var out []bus.Message
	for _, m := range ms {
		if m.Labels["kind"] == "commander-start-clarify" && m.Labels["start.source"] == strconv.FormatInt(source, 10) {
			out = append(out, m)
		}
	}
	return out
}

func (f *startFixture) ready(repo, slug string) string {
	f.t.Helper()
	if repo != "dotfiles" {
		_, err := f.s.Store.AddRepo(repo, f.t.TempDir(), "")
		must(f.t, err)
	}
	r, err := f.s.ledger().Create(mission.Mission{Repo: repo, Slug: slug, Title: slug, Goal: "Start it", Kind: "research", Steps: []mission.Step{{Title: "Do", Output: "result.md"}}})
	must(f.t, err)
	return r.Handle
}

func TestCommanderDelegatedStartStartsOnceAndReports(t *testing.T) {
	f := newStartFixture(t)
	source := f.post("ana", bus.CommanderChannel, "Start dotfiles/lifecycle-crew.")
	out, err := f.start(source.ID, f.h)
	if err != nil {
		t.Fatalf("delegated start: %v", err)
	}
	machine := f.s.Git.Machine()
	if out.Mission != f.h || out.Source != source.ID || out.Outcome != "started" || out.Host != machine || out.Captain != crewCaptain || out.Sortie != 1 || out.Session == "" || out.Report == 0 || out.Duplicate {
		t.Fatalf("outcome = %+v", out)
	}
	pi := f.c.waitCalls(t, "pi", 1)
	if len(pi) != 1 {
		t.Fatalf("captain launches = %d", len(pi))
	}
	r := load(t, f.s, f.h)
	if r.State.Status != mission.StatusRunning || r.State.Sortie != 1 || len(r.State.Sorties) != 1 || r.State.Sorties[0].Request != source.ID || r.State.Sorties[0].Captain != crewCaptain || r.State.Sorties[0].Machine != machine {
		t.Fatalf("sortie record = %+v", r.State.Sorties)
	}
	reports := f.reports(source.ID)
	if len(reports) != 1 || reports[0].ID != out.Report || reports[0].Author != "ana/commander" || reports[0].Channel != bus.CommanderChannel {
		t.Fatalf("reports = %+v", reports)
	}
	rep := reports[0]
	if rep.Labels["start.mission"] != f.h || rep.Labels["start.host"] != machine || rep.Labels["start.outcome"] != "started" || rep.Labels["start.captain"] != crewCaptain || rep.Labels["start.session"] != out.Session || rep.Labels["start.sortie"] != "1" {
		t.Fatalf("report labels = %+v", rep.Labels)
	}
	for _, want := range []string{f.h, crewCaptain, "#" + strconv.FormatInt(source.ID, 10), machine, out.Session} {
		if !strings.Contains(rep.Text, want) {
			t.Fatalf("report text lacks %q: %s", want, rep.Text)
		}
	}
	replay, err := f.start(source.ID, f.h)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replay.Duplicate || replay.Report != out.Report || replay.Captain != crewCaptain || replay.Session != out.Session {
		t.Fatalf("replay = %+v", replay)
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(f.c.calls(t, "pi")); got != 1 {
		t.Fatalf("replay launched another captain: %d", got)
	}
	if got := len(f.reports(source.ID)); got != 1 {
		t.Fatalf("replay posted %d reports", got)
	}
	if r := load(t, f.s, f.h); len(r.State.Sorties) != 1 {
		t.Fatalf("replay changed sorties: %+v", r.State.Sorties)
	}
}

func TestCommanderDelegatedStartReportsInTheChatThatAsked(t *testing.T) {
	f := newStartFixture(t)
	chat := bus.CommanderChat("dotfiles")
	source := f.post("ana", chat, "Start dotfiles/lifecycle-crew.")
	out, err := f.start(source.ID, f.h)
	must(t, err)
	again, err := f.start(source.ID, f.h)
	must(t, err)
	ms, err := f.store().Read(context.Background(), bus.ReadFilter{Channel: chat, Labels: map[string]string{"kind": "commander-start"}})
	must(t, err)
	if len(ms) != 1 || ms[0].ID != out.Report || !again.Duplicate || len(f.reports(source.ID)) != 0 {
		t.Fatalf("reports in %s = %+v", chat, ms)
	}
}

func TestCommanderDelegatedStartByLinkedTicket(t *testing.T) {
	for _, tc := range []struct {
		name, text string
	}{
		{"id", "Start ENG-123."},
		{"url", "Start https://linear.app/ana/issue/ENG-123."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStartFixture(t)
			m := mission.Mission{Repo: "dotfiles", Slug: "ticketed", Title: "Ticketed", Goal: "Start by ticket", Kind: "research", Steps: []mission.Step{{Title: "Do", Output: "result.md"}}}
			mission.NormalizeMission(&m)
			m.ID, m.Schema, m.Created, m.Body = mission.UID("mission-"), 1, mission.Now(), "# Ticketed\n\n## Goal\nStart by ticket\n"
			r, err := f.s.Store.CreateQueued(m, nil, func(st *mission.State) {
				st.Ticket = &mission.Ticket{Tracker: "linear", ID: "ENG-123", URL: "https://linear.app/ana/issue/ENG-123"}
			})
			must(t, err)
			source := f.post("ana", bus.CommanderChannel, tc.text)
			out, err := f.start(source.ID, "")
			if err != nil {
				t.Fatalf("ticket start: %v", err)
			}
			if out.Mission != r.Handle || out.Outcome != "started" || out.Captain != "captain-ticketed" {
				t.Fatalf("outcome = %+v", out)
			}
			f.c.waitCalls(t, "pi", 1)
		})
	}
}

func TestCommanderDelegatedStartConcurrentAndRedelivered(t *testing.T) {
	f := newStartFixture(t)
	source := f.post("ana", bus.CommanderChannel, "Start dotfiles/lifecycle-crew.")
	argv := []string{"--json", "start", f.h, "--as", "commander", "--source", strconv.FormatInt(source.ID, 10)}
	cmds := make([]*exec.Cmd, 2)
	outs := make([]io.ReadCloser, 2)
	for i := range cmds {
		cmds[i], outs[i] = commanderProcess(t, "ana", argv...)
	}
	envs := make([]cliEnvelope, 2)
	for i := range cmds {
		b, err := io.ReadAll(outs[i])
		must(t, err)
		if err := cmds[i].Wait(); err != nil {
			t.Fatalf("process %d: %v\n%s", i, err, b)
		}
		if err := json.Unmarshal(b, &envs[i]); err != nil {
			t.Fatalf("process %d output: %v\n%s", i, err, b)
		}
		if !envs[i].OK {
			t.Fatalf("process %d failed: %s", i, envs[i].Error.Code+" "+envs[i].Error.Message)
		}
	}
	var first, second delegate.StartOutcome
	must(t, json.Unmarshal(envs[0].Data, &first))
	must(t, json.Unmarshal(envs[1].Data, &second))
	if first.Outcome != "started" || second.Outcome != "started" || first.Report == 0 || first.Report != second.Report || first.Captain != crewCaptain || second.Captain != crewCaptain || first.Session != second.Session {
		t.Fatalf("first = %+v second = %+v", first, second)
	}
	if first.Duplicate == second.Duplicate {
		t.Fatalf("one handler must be the first start: %+v %+v", first, second)
	}
	f.c.waitCalls(t, "pi", 1)
	time.Sleep(200 * time.Millisecond)
	if got := len(f.c.calls(t, "pi")); got != 1 {
		t.Fatalf("concurrent handling launched %d captains", got)
	}
	if got := len(f.reports(source.ID)); got != 1 {
		t.Fatalf("concurrent handling posted %d reports", got)
	}
	r := load(t, f.s, f.h)
	if r.State.Status != mission.StatusRunning || len(r.State.Sorties) != 1 || r.State.Sorties[0].Request != source.ID {
		t.Fatalf("concurrent sorties = %+v", r.State.Sorties)
	}
	replay, err := f.start(source.ID, f.h)
	if err != nil || !replay.Duplicate || replay.Report != first.Report {
		t.Fatalf("later replay = %+v, %v", replay, err)
	}
	if got := len(f.c.calls(t, "pi")); got != 1 {
		t.Fatalf("later replay launched another captain: %d", got)
	}
}

func TestCommanderDelegatedStartRejectsUnverifiedAndNonStartRequests(t *testing.T) {
	f := newStartFixture(t)
	root := f.post("ana", bus.CommanderChannel, "Hello.")
	cases := []struct {
		name   string
		author string
		text   string
		re     int64
		code   string
	}{
		{name: "agent authored", author: "ana/commander", text: "Start dotfiles/lifecycle-crew.", code: "forbidden"},
		{name: "clone authored", author: "ana/captain-lifecycle-crew", text: "Start dotfiles/lifecycle-crew.", code: "forbidden"},
		{name: "quoted reply", author: "ana", text: "Start dotfiles/lifecycle-crew.", re: root.ID, code: "forbidden"},
		{name: "wrong sender", author: "bo", text: "Start dotfiles/lifecycle-crew.", code: "forbidden"},
		{name: "not start status", author: "ana", text: "Is dotfiles/lifecycle-crew ready?", code: "not_a_start_request"},
		{name: "not start define", author: "ana", text: "Define dotfiles/lifecycle-crew.", code: "not_a_start_request"},
		{name: "not start message", author: "ana", text: "Send a message to captain-lifecycle-crew.", code: "not_a_start_request"},
		{name: "not start check", author: "ana", text: "Check the status of dotfiles/lifecycle-crew.", code: "not_a_start_request"},
		{name: "negated", author: "ana", text: "Do not start dotfiles/lifecycle-crew.", code: "not_a_start_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := bus.PostInput{Channel: bus.CommanderChannel, Author: tc.author, Text: tc.text, Re: tc.re}
			p, err := f.store().Post(context.Background(), in)
			must(t, err)
			out, err := f.start(p.Message.ID, f.h)
			if err == nil {
				t.Fatalf("accepted %s: %+v", tc.name, out)
			}
			d, ok := err.(*mission.DomainError)
			if !ok {
				t.Fatalf("error = %v", err)
			}
			if d.Code != tc.code {
				t.Fatalf("code = %s, want %s (%v)", d.Code, tc.code, err)
			}
		})
	}
	agentSource := f.post("ana/commander", bus.CommanderChannel, "Start dotfiles/lifecycle-crew.")
	if _, err := f.start(agentSource.ID, f.h); err == nil {
		t.Fatal("agent authored source accepted")
	}
	channelSource := f.post("ana", "general", "Start dotfiles/lifecycle-crew.")
	if _, err := f.start(channelSource.ID, f.h); err == nil {
		t.Fatal("source outside commander channel accepted")
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(f.c.calls(t, "pi")); got != 0 {
		t.Fatalf("rejected requests launched %d captains", got)
	}
	r := load(t, f.s, f.h)
	if r.State.Status != mission.StatusReady || r.State.Sortie != 0 || len(r.State.Sorties) != 0 {
		t.Fatalf("rejected requests changed the mission: %+v", r.State)
	}
	if ms := f.reports(0); len(ms) != 0 {
		t.Fatalf("rejected requests posted reports: %+v", ms)
	}
}

func TestCommanderDelegatedStartRejectsMismatchAmbiguousAndNonReady(t *testing.T) {
	t.Run("mismatch", func(t *testing.T) {
		f := newStartFixture(t)
		other := f.ready("dotfiles", "other-mission")
		source := f.post("ana", bus.CommanderChannel, "Start dotfiles/lifecycle-crew.")
		out, err := f.start(source.ID, other)
		wantCode(t, err, "mismatch")
		if out.Outcome == "started" {
			t.Fatalf("mismatch started: %+v", out)
		}
	})
	t.Run("ambiguous", func(t *testing.T) {
		f := newStartFixture(t)
		f.ready("dotfiles", "reboot")
		f.ready("ops", "reboot")
		source := f.post("ana", bus.CommanderChannel, "Start the reboot mission.")
		out, err := f.start(source.ID, "")
		wantCode(t, err, "ambiguous_target")
		if len(out.Candidates) != 2 || out.Question == 0 || out.Outcome != "clarify" {
			t.Fatalf("outcome = %+v", out)
		}
		for i := 0; i < 2; i++ {
			if _, err := f.start(source.ID, "reboot"); err == nil {
				t.Fatal("ambiguous replay accepted")
			}
		}
		questions := f.clarifies(source.ID)
		if len(questions) != 1 || questions[0].Author != "ana/commander" || !strings.Contains(questions[0].Text, "dotfiles/reboot") || !strings.Contains(questions[0].Text, "ops/reboot") || !strings.Contains(questions[0].Text, "Nothing was started") {
			t.Fatalf("clarifications = %+v", questions)
		}
		for _, h := range []string{"dotfiles/reboot", "ops/reboot"} {
			if r := load(t, f.s, h); r.State.Status != mission.StatusReady || len(r.State.Sorties) != 0 {
				t.Fatalf("%s changed: %+v", h, r.State)
			}
		}
	})
	t.Run("non-ready", func(t *testing.T) {
		f := newStartFixture(t)
		_, err := f.s.ledger().Update(f.h, func(r *mission.Record) error {
			r.State.Status = mission.StatusRunning
			return nil
		})
		must(t, err)
		source := f.post("ana", bus.CommanderChannel, "Start dotfiles/lifecycle-crew.")
		out, err := f.start(source.ID, f.h)
		wantCode(t, err, "not_ready")
		if out.Outcome != "blocked" || out.Report == 0 || !strings.Contains(out.Blocker, "running, not ready") {
			t.Fatalf("outcome = %+v", out)
		}
		reports := f.reports(source.ID)
		if len(reports) != 1 || reports[0].Author != "ana/commander" || reports[0].Labels["start.outcome"] != "blocked" || reports[0].Labels["start.code"] != "not_ready" || !strings.Contains(reports[0].Text, "running, not ready") {
			t.Fatalf("reports = %+v", reports)
		}
		replay, err := f.start(source.ID, f.h)
		wantCode(t, err, "not_ready")
		if !replay.Duplicate || replay.Report != out.Report {
			t.Fatalf("replay = %+v", replay)
		}
		if got := len(f.reports(source.ID)); got != 1 {
			t.Fatalf("replay posted %d reports", got)
		}
	})
}

func TestCommanderDelegatedStartUnavailableHost(t *testing.T) {
	f := newStartFixture(t)
	_, err := f.s.ledger().Update(f.h, func(r *mission.Record) error {
		if r.Mission.Labels == nil {
			r.Mission.Labels = mission.Labels{}
		}
		r.Mission.Labels["machine"] = "devbox"
		return nil
	})
	must(t, err)
	source := f.post("ana", bus.CommanderChannel, "Start dotfiles/lifecycle-crew on the devbox.")
	out, err := f.start(source.ID, f.h)
	wantCode(t, err, "wrong_machine")
	if out.Outcome != "blocked" || out.Host != "devbox" || !strings.Contains(out.Blocker, "devbox") || !strings.Contains(out.Blocker, f.s.Git.Machine()) {
		t.Fatalf("outcome = %+v err=%v", out, err)
	}
	reports := f.reports(source.ID)
	if len(reports) != 1 || reports[0].Author != "ana/commander" || reports[0].Labels["start.host"] != "devbox" || reports[0].Labels["start.outcome"] != "blocked" || !strings.Contains(reports[0].Text, "devbox") {
		t.Fatalf("reports = %+v", reports)
	}
	replay, err := f.start(source.ID, f.h)
	wantCode(t, err, "wrong_machine")
	if !replay.Duplicate || replay.Report != out.Report {
		t.Fatalf("replay = %+v", replay)
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(f.c.calls(t, "pi")); got != 0 {
		t.Fatalf("unavailable host launched %d captains", got)
	}
	if r := load(t, f.s, f.h); r.State.Status != mission.StatusReady || len(r.State.Sorties) != 0 {
		t.Fatalf("unavailable host changed the mission: %+v", r.State)
	}
	if got := len(f.reports(source.ID)); got != 1 {
		t.Fatalf("replay posted %d reports", got)
	}
}

func TestCommanderCannotStartWithoutVerifiedRequest(t *testing.T) {
	f := newStartFixture(t)
	for _, argv := range [][]string{
		{"start", f.h, "--as", "commander"},
		{"stop", f.h, "--as", "commander"},
		{"resume", f.h, "--as", "commander"},
		{"reopen", f.h, "--as", "commander"},
		{"cancel", f.h, "--note", "no", "--as", "commander"},
		{"accept", f.h, "--note", "no", "--as", "commander"},
	} {
		if _, err := generalCLI(t, f.s, argv...); err == nil {
			t.Fatalf("commander allowed %v", argv)
		} else {
			wantCode(t, err, "forbidden")
		}
	}
	if _, err := generalCLI(t, f.s, "start", f.h, "--as", "commander", "--source", "999999"); err == nil {
		t.Fatal("commander used a missing request")
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(f.c.calls(t, "pi")); got != 0 {
		t.Fatalf("refused commands launched %d captains", got)
	}
	if r := load(t, f.s, f.h); r.State.Status != mission.StatusReady || len(r.State.Sorties) != 0 {
		t.Fatalf("refused commands changed the mission: %+v", r.State)
	}
}

func TestCommanderDelegatedStartNotAStartText(t *testing.T) {
	f := newStartFixture(t)
	for _, text := range []string{
		"The captain said \"Start dotfiles/lifecycle-crew.\"",
		"Quote: Start dotfiles/lifecycle-crew.",
		"Should I start dotfiles/lifecycle-crew?",
	} {
		source := f.post("ana", bus.CommanderChannel, text)
		_, err := f.start(source.ID, f.h)
		if err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
}

func commanderProcess(t *testing.T, user string, argv ...string) (*exec.Cmd, io.ReadCloser) {
	t.Helper()
	raw, err := json.Marshal(argv)
	must(t, err)
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, cliMode+"=") || strings.HasPrefix(kv, helperArgv+"=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, helperArgv+"="+string(raw), "USER="+user, "MISSION_ACTOR=")
	cmd := exec.Command(os.Args[0])
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	cmd.Stderr = os.Stderr
	must(t, cmd.Start())
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	return cmd, stdout
}
