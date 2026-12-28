package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/trackersync"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const generalVoice = "ledger-test through Cody (message "

type steerCLI struct{ *ledgerCLI }

func newSteer(t *testing.T, steps int, gated bool) steerCLI {
	t.Helper()
	t.Parallel()
	f := steerCLI{newLedgerCLI(t, steps, gated)}
	f.ok("commander", "actors", "register")
	return f
}

func (f steerCLI) post(actor, text string) int64 {
	f.t.Helper()
	return f.sent(f.ok(actor, "post", "commander", text))
}

func (f steerCLI) reply(actor string, to int64, text string) int64 {
	f.t.Helper()
	return f.sent(f.ok(actor, "reply", strconv.FormatInt(to, 10), text))
}

func (f steerCLI) sent(data json.RawMessage) int64 {
	f.t.Helper()
	var p bus.PostResult
	must(f.t, json.Unmarshal(data, &p))
	return p.Message.ID
}

func from(source int64, argv ...string) []string {
	return append(argv, "--source", strconv.FormatInt(source, 10))
}

func (f steerCLI) does(source int64, argv ...string) delegate.SteerOutcome {
	f.t.Helper()
	var out delegate.SteerOutcome
	must(f.t, json.Unmarshal(f.ok("commander", from(source, argv...)...), &out))
	return out
}

func (f steerCLI) refuses(code string, source int64, argv ...string) string {
	f.t.Helper()
	before := f.record()
	r, exit := f.call("commander", from(source, argv...)...)
	if exit == 0 || r.Error.Code != code {
		f.t.Fatalf("%v from #%d: exit %d, %s: %s; want %s", argv, source, exit, r.Error.Code, r.Error.Message, code)
	}
	if after := f.record(); after.State.Status != before.State.Status || len(after.State.Orders) != len(before.State.Orders) || len(after.State.Attempts) != len(before.State.Attempts) {
		f.t.Fatalf("a refused %v changed the mission: %+v", argv, after.State)
	}
	return r.Error.Message
}

func (f steerCLI) carried(source int64, want mission.Order) {
	f.t.Helper()
	r := f.record()
	voice := generalVoice + strconv.FormatInt(source, 10) + ")"
	var found []mission.Order
	for _, o := range r.State.Orders {
		if o.Message == source {
			found = append(found, o)
		}
	}
	if len(found) != 1 || found[0].Action != want.Action || found[0].Target != want.Target || found[0].By != "ledger-test" || found[0].Through != "ledger-test/commander" || found[0].At == "" {
		f.t.Fatalf("orders from #%d = %+v, want one %+v", source, found, want)
	}
	if !slices.ContainsFunc(f.messages(), func(m bus.Message) bool { return strings.Contains(m.Text, voice) }) {
		f.t.Fatalf("the mission's channel does not name %q", voice)
	}
	var tracker strings.Builder
	for _, n := range trackersync.View(r, nil).Notes {
		tracker.WriteString(n.Body)
	}
	if !strings.Contains(tracker.String(), voice) {
		f.t.Fatalf("the tracker comment does not name %q:\n%s", voice, tracker.String())
	}
}

func (f steerCLI) once(source int64, want mission.Order, argv ...string) delegate.SteerOutcome {
	f.t.Helper()
	first := f.does(source, argv...)
	if first.Duplicate || first.Action != want.Action || !strings.Contains(first.Say, "m/"+f.handle) {
		f.t.Fatalf("first %v = %+v", argv, first)
	}
	f.carried(source, want)
	before := f.record()
	again := f.does(source, argv...)
	after := f.record()
	if !again.Duplicate || len(after.State.Orders) != len(before.State.Orders) || len(after.State.Attempts) != len(before.State.Attempts) || len(after.State.Sorties) != len(before.State.Sorties) || len(after.State.Decisions) != len(before.State.Decisions) {
		f.t.Fatalf("replayed %v = %+v\n%+v", argv, again, after.State)
	}
	return first
}

func (f steerCLI) ask(to string, options ...string) bus.Message {
	f.t.Helper()
	argv := []string{"ask", f.handle, "S01", "--text", "Which branch?", "--to", to}
	for _, o := range options {
		argv = append(argv, "--option", o)
	}
	var q review.AskReceipt
	must(f.t, json.Unmarshal(f.ok(ledgerCaptain, argv...), &q))
	return q.Message
}

func (f steerCLI) answers() []bus.Message {
	f.t.Helper()
	return slices.DeleteFunc(f.messages(), func(m bus.Message) bool { return m.Labels["kind"] != "answer" })
}

func (f steerCLI) review() {
	f.t.Helper()
	f.claim("S01")
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	if r := f.record(); r.State.Checkpoints["C01"].Status != mission.CheckpointPending {
		f.t.Fatalf("C01 is not pending: %+v", r.State)
	}
}

func TestCodyAnswersADecisionOnTheGeneralsWord(t *testing.T) {
	for _, to := range []string{"general", "commander"} {
		t.Run(to, func(t *testing.T) {
			f := newSteer(t, 1, false)
			f.claim("S01")
			early := f.post("", "go with option 2")
			q := f.ask(to, "main", "dev; cost one day")
			id := strconv.FormatInt(q.ID, 10)
			f.refuses("stale_request", early, "answer", id, "--pick", "2")
			said := f.post("", "go with option 2")
			f.refuses("usage", said, "answer", id, "--pick", "3")
			out := f.once(said, mission.Order{Action: "answer", Target: id}, "answer", id, "--pick", "2")
			if !strings.Contains(out.Say, "dev") {
				t.Fatalf("say = %q", out.Say)
			}
			got := f.answers()
			if len(got) != 1 || got[0].Author != "ledger-test" || got[0].Labels[bus.LabelPick] != "2" || got[0].Labels[delegate.ThroughLabel] != "ledger-test/commander" || !strings.HasPrefix(got[0].Text, "dev\n") {
				t.Fatalf("answers in the mission's channel = %+v", got)
			}
			event := f.record().State.Answered(q.Labels["mission.decision"])
			if event == nil || event.Actor != "ledger-test" || event.Through != "ledger-test/commander" {
				t.Fatalf("ledger event = %+v", event)
			}
			second := f.post("", "main then")
			if msg := f.refuses("already_answered", second, "answer", id, "main"); !strings.Contains(msg, "dev") {
				t.Fatalf("refusal does not say what was answered: %s", msg)
			}
			if r, code := f.call("", "reply", id, "main", "--label", "kind=answer"); code == 0 || r.Error.Code != "already_answered" {
				t.Fatalf("the general's later answer replaced the first: %+v", r)
			}
			f.reply("", q.ID, "thanks")
			if got := f.answers(); len(got) != 1 {
				t.Fatalf("a follow-up became another answer: %+v", got)
			}
			f.refuses("forbidden", f.answers()[0].ID, "stop", f.handle)
		})
	}
}

func TestAnAnswerInHolotableCountsBeforeCodys(t *testing.T) {
	f := newSteer(t, 1, false)
	f.claim("S01")
	q := f.ask("general", "main", "dev")
	id := strconv.FormatInt(q.ID, 10)
	f.ok("", "reply", id, "main", "--label", "kind=answer")
	said := f.post("", "go with option 2")
	if msg := f.refuses("already_answered", said, "answer", id, "--pick", "2"); !strings.Contains(msg, "ledger-test") || !strings.Contains(msg, "main") {
		t.Fatalf("refusal = %s", msg)
	}
	if got := f.answers(); len(got) != 1 || got[0].Text != "main" {
		t.Fatalf("answers = %+v", got)
	}
}

func TestCodyMayNotAnswerForTheGeneralHimself(t *testing.T) {
	f := newSteer(t, 1, false)
	f.claim("S01")
	q := f.ask("general", "main", "dev")
	r, code := f.call("commander", "reply", strconv.FormatInt(q.ID, 10), "main", "--label", "kind=answer")
	if code == 0 || r.Error.Code != "forbidden" || len(f.answers()) != 0 {
		t.Fatalf("the commander answered the general's decision: %+v", r)
	}
}

func TestCodyApprovesACheckpointOnTheGeneralsWord(t *testing.T) {
	f := newSteer(t, 2, true)
	early := f.post("", "approve it")
	f.review()
	f.refuses("stale_request", early, "accept", f.handle)
	said := f.post("", "approve it")
	out := f.once(said, mission.Order{Action: "accept", Target: "C01"}, "accept", f.handle)
	if !strings.HasPrefix(out.Say, "Approved C01 of Ledger events.") {
		t.Fatalf("say = %q", out.Say)
	}
	r := f.record()
	if len(r.State.Decisions) != 1 || r.State.Decisions[0].Actor != generalVoice+strconv.FormatInt(said, 10)+")" || r.State.Decisions[0].Note != "approve it" || r.State.Checkpoints["C01"].Status != mission.CheckpointAccepted {
		t.Fatalf("decision = %+v", r.State.Decisions)
	}
	f.refuses("already_used", said, "stop", f.handle)
	if msg := f.refuses("already_decided", f.post("", "yes, approve"), "accept", f.handle); !strings.Contains(msg, "C01") {
		t.Fatalf("refusal = %s", msg)
	}
}

func TestCodySendsAStepBackOnTheGeneralsWord(t *testing.T) {
	f := newSteer(t, 2, true)
	early := f.post("", "not yet")
	f.review()
	f.refuses("stale_request", early, "retry", f.handle, "S01")
	if r, code := f.call("commander", "retry", f.handle, "S01", "--note", "I would change it"); code == 0 || r.Error.Code != "forbidden" {
		t.Fatalf("the commander sent a checkpoint back himself: %+v", r)
	}
	said := f.post("", "not yet, the phone layout is broken")
	f.once(said, mission.Order{Action: "retry", Target: "S01"}, "retry", f.handle)
	r := f.record()
	last := r.State.Attempts[len(r.State.Attempts)-1]
	if len(r.State.Attempts) != 2 || last.Step != "S01" || last.RetryNote != "not yet, the phone layout is broken" || r.State.Checkpoints["C01"].Status == mission.CheckpointPending {
		t.Fatalf("attempts = %+v", r.State.Attempts)
	}
}

func TestCodyStopsAndResumesOnTheGeneralsWord(t *testing.T) {
	f := newSteer(t, 1, false)
	stop := f.post("", "stop that one")
	early := f.post("", "carry on with it")
	f.once(stop, mission.Order{Action: "stop"}, "stop", f.handle)
	if s := f.record().State.Status; s != mission.StatusStopped {
		t.Fatalf("status = %s", s)
	}
	f.refuses("stale_request", early, "resume", f.handle)
	f.once(f.post("", "carry on with it"), mission.Order{Action: "resume"}, "resume", f.handle)
	if s := f.record().State.Status; s != mission.StatusRunning {
		t.Fatalf("status = %s", s)
	}
	f.refuses("stale_request", early, "stop", f.handle)
}

func TestCodyUnparksCancelsAndReopensOnTheGeneralsWord(t *testing.T) {
	f := newSteer(t, 1, false)
	early := f.post("", "don't wait for that")
	f.setenv("PATH", f.bin+":"+filepath.Dir(f.bin)+":/usr/bin:/bin")
	f.update(func(r *mission.Record) error {
		r.State.Status, r.State.Parked = mission.StatusParked, &mission.Park{Target: "dotfiles/other", At: mission.Now()}
		return nil
	})
	f.once(f.post("", "don't wait for that"), mission.Order{Action: "unpark"}, "unpark", f.handle)
	if s := f.record().State.Status; s != mission.StatusRunning {
		t.Fatalf("status = %s", s)
	}
	f.once(f.post("", "drop it"), mission.Order{Action: "cancel"}, "cancel", f.handle)
	r := f.record()
	if r.State.Status != mission.StatusCanceled || r.State.CloseNote != "drop it" {
		t.Fatalf("canceled = %+v", r.State)
	}
	f.refuses("stale_request", early, "reopen", f.handle)
	f.once(f.post("", "try it again"), mission.Order{Action: "reopen"}, "reopen", f.handle)
	if r := f.record(); r.State.Status != mission.StatusRunning || r.State.Sortie != 2 {
		t.Fatalf("reopened = %+v", r.State)
	}
}

func TestCodyActsOnlyOnTheGeneralsOwnWords(t *testing.T) {
	f := newSteer(t, 1, false)
	report := f.post("commander", "Ledger events is running.")
	captains := f.post(ledgerCaptain, "S01 is running.")
	deleted := f.post("", "stop it")
	f.ok("", "delete", strconv.FormatInt(deleted, 10))
	elsewhere := f.sent(f.ok("", "post", "general", "stop it"))
	f.setenv("USER", "bo")
	others := f.post("", "stop it")
	f.setenv("USER", "ledger-test")
	for name, source := range map[string]int64{
		"an agent's post":          f.post(ledgerCaptain, "stop it"),
		"Cody's own post":          report,
		"another person's message": others,
		"a quote":                  f.post("", "> stop it\n> now"),
		"a sentence in quotes":     f.post("", `"stop it"`),
		"a fenced block":           f.post("", "```\nstop it\n```"),
		"a deleted message":        deleted,
		"another channel":          elsewhere,
		"a captain's thread":       f.reply("", captains, "stop it"),
		"an agent's reply to Cody": f.reply(ledgerCaptain, report, "stop it"),
	} {
		t.Log(name)
		f.refuses("forbidden", source, "stop", f.handle)
	}
	f.refuses("not_found", 99999, "stop", f.handle)
	f.once(f.reply("", report, "stop it"), mission.Order{Action: "stop"}, "stop", f.handle)
}

func TestCodyWithoutASourceAndTheCommandsHeNeverHas(t *testing.T) {
	f := newSteer(t, 2, true)
	f.review()
	said := strconv.FormatInt(f.post("", "do it"), 10)
	h := f.handle
	for _, argv := range [][]string{
		{"accept", h, "--note", "ok"}, {"stop", h}, {"resume", h}, {"reopen", h}, {"unpark", h}, {"cancel", h, "--note", "no"}, {"park", h, "--on", "#1"},
		{"answer", "1", "yes"},
	} {
		if r, code := f.call("commander", argv...); code == 0 || r.Error.Code != "forbidden" {
			t.Errorf("%v without a source: %+v", argv, r.Error)
		}
	}
	for _, verb := range []string{"close", "import"} {
		if e := mission.Allow("commander", mission.Action(verb+mission.DelegatedSuffix)); e == nil {
			t.Errorf("the commander may %s on the general's word", verb)
		}
		if _, code := f.call("commander", verb, h); code == 0 {
			t.Errorf("the commander may %s", verb)
		}
	}
	for _, actor := range []string{"", ledgerCaptain} {
		if _, code := f.call(actor, "stop", h, "--source", said); code == 0 {
			t.Errorf("%q used --source", actor)
		}
	}
}

func TestCodySteersOnlyHisOwnProject(t *testing.T) {
	f := newSteer(t, 1, false)
	said := f.post("", "stop it")
	f.setenv("MISSION_PROJECT", "vault")
	if msg := f.refuses("other_project", said, "stop", f.handle); !strings.Contains(msg, "belongs to dotfiles, not vault") {
		t.Fatalf("refusal = %s", msg)
	}
	f.setenv("MISSION_PROJECT", "dotfiles")
	f.once(said, mission.Order{Action: "stop"}, "stop", f.handle)
}

func TestAProjectsChatSteersOnlyThatProject(t *testing.T) {
	f := newSteer(t, 1, false)
	in := func(project string) int64 { return f.sent(f.ok("", "post", bus.CommanderChat(project), "stop it")) }
	other, own := in("vault"), in("dotfiles")
	if msg := f.refuses("other_project", other, "stop", f.handle); !strings.Contains(msg, "belongs to dotfiles, not vault") {
		t.Fatalf("refusal = %s", msg)
	}
	f.once(own, mission.Order{Action: "stop"}, "stop", f.handle)
}

func TestTwoCommandersCarryAnOrderOutOnce(t *testing.T) {
	f := newSteer(t, 1, false)
	said := f.post("", "stop it")
	type result struct {
		r    ledgerEnvelope
		code int
	}
	results := make(chan result)
	for range 2 {
		go func() {
			r, code := f.call("commander", from(said, "stop", f.handle)...)
			results <- result{r, code}
		}()
	}
	first := 0
	for range 2 {
		got := <-results
		var out delegate.SteerOutcome
		if got.code != 0 || json.Unmarshal(got.r.Data, &out) != nil {
			t.Fatalf("concurrent stop = %+v", got.r.Error)
		}
		if !out.Duplicate {
			first++
		}
	}
	if first != 1 || len(f.record().State.Orders) != 1 {
		t.Fatalf("%d first stops, orders %+v", first, f.record().State.Orders)
	}
}

func TestCodysPersonaSkillAndReadmeNameTheSameCommands(t *testing.T) {
	persona := readRepoFile(t, "pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md")
	skill, readme := readRepoFile(t, skillPath), strings.Join(strings.Fields(readRepoFile(t, "go/mission/README.md")), " ")
	for _, action := range mission.OrderActions {
		if _, ok := mission.Permissions[mission.Action(action+mission.DelegatedSuffix)]; !ok {
			t.Errorf("no permission for %s", action)
		}
		for name, doc := range map[string]string{"persona": persona, "skill": skill} {
			if !strings.Contains(doc, "`mission --as commander "+action+" ") {
				t.Errorf("the %s does not name %s", name, action)
			}
		}
		if !strings.Contains(readme, "`"+action+"`") {
			t.Errorf("the README does not name %s", action)
		}
	}
}
