package runs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func endedRun(t *testing.T, s *testApp, h, harness, session string, edit func(*mission.Attempt)) mission.Attempt {
	t.Helper()
	c, e := s.Claim(h, "", claims.RunSpec{Actor: "scout", Harness: harness, SessionID: session, Take: true})
	must(t, e)
	_, e = s.mutate(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, c.Attempt.ID)
		if e != nil {
			return e
		}
		if edit != nil {
			edit(a)
		}
		return nil
	})
	must(t, e)
	_, e = s.Release(h, "S01", c.Attempt.ID, "")
	must(t, e)
	return runOf(t, s, h, c.Attempt.ID)
}

func windowLine(t *testing.T, f *rexFake) (string, map[string]any) {
	t.Helper()
	args := f.argsFor("session.new_window")
	if len(args) == 0 {
		t.Fatal("no window opened")
	}
	a := args[len(args)-1]
	opts := a["layout"].(map[string]any)["block"].(map[string]any)["options"].(map[string]any)
	return opts["command"].([]any)[3].(string), a
}

func TestOpenFocusesALiveBlock(t *testing.T) {
	fakeHarnesses(t)
	f := fakeRex(t)
	f.sessions = append(f.sessions, "army")
	s, h := fixture(t)
	c, e := s.Claim(h, "S01", claims.RunSpec{Actor: "scout", Harness: "claude", Seat: &mission.Seat{Mux: "rex", Session: "army", Window: "window:09", Block: "block:10"}})
	must(t, e)
	must(t, s.Beat(h, c.Attempt.ID))
	v, e := s.Open(h, "S01", "", false)
	must(t, e)
	got := f.argsFor("session.focus_block")
	if v.Action != "focused" || len(got) != 1 || got[0]["session_id"] != "session:army" || got[0]["block_id"] != "block:10" {
		t.Fatalf("open must focus the live block: %+v %+v", v, got)
	}
	if r, _ := s.Load(h); len(r.State.Attempts) != 1 {
		t.Fatal("open must never claim")
	}
}

func TestOpenFocusesALiveBlockWhereverRexHasMovedIt(t *testing.T) {
	fakeHarnesses(t)
	f := fakeRex(t)
	f.sessions = append(f.sessions, "army", "dotfiles")
	f.windows["dotfiles"] = []string{"moved"}
	block := f.rootBlock("dotfiles", "moved")
	s, h := fixture(t)
	c, e := s.Claim(h, "S01", claims.RunSpec{Actor: "pi", Harness: "pi", Seat: &mission.Seat{Mux: "rex", Session: "army", Window: "window:09", Block: block}})
	must(t, e)
	must(t, s.Beat(h, c.Attempt.ID))
	_, e = s.Open(h, "S01", "", false)
	must(t, e)
	if got := f.argsFor("session.focus_block"); len(got) != 1 || got[0]["session_id"] != "session:dotfiles" || got[0]["block_id"] != block {
		t.Fatalf("open must focus the block in the session that holds it now: %+v", got)
	}
}

func TestOpenTypesTheResumeCommandInANewWindowPerHarness(t *testing.T) {
	fakeHarnesses(t)
	f := fakeRex(t)
	f.sessions = append(f.sessions, "army")
	t.Setenv("REX_SESSION", "army")
	for _, hs := range harness.Harnesses {
		t.Run(hs.Name, func(t *testing.T) {
			s, h := fixture(t)
			a := endedRun(t, s, h, hs.Name, "sess-"+hs.Name, nil)
			v, e := s.Open(h, "S01", "", false)
			must(t, e)
			want := strings.Join(quoteAll(harness.Expand(hs.Resume, map[string]string{"session": "sess-" + hs.Name, "message": ""})), " ")
			line, args := windowLine(t, f)
			opts := args["layout"].(map[string]any)["block"].(map[string]any)["options"].(map[string]any)
			if v.Action != "window" || v.Command != want || opts["cwd"] != a.Cwd || args["window_label"] != "test-mission S01 scout" {
				t.Fatalf("open: %+v %+v", v, args)
			}
			if strings.HasPrefix(line, "exec "+want) || !strings.Contains(line, "Resume with: "+want) {
				t.Fatalf("without --go the command is shown, not run: %s", line)
			}
			_, e = s.Open(h, "S01", a.ID, true)
			must(t, e)
			if line, _ := windowLine(t, f); line != "exec env "+strings.Join(ledger.ShellWords(ledger.StateEnv(s.Files.VaultPath())), " ")+" "+want {
				t.Fatalf("--go runs the resume command: %s", line)
			}
		})
	}
}

func quoteAll(argv []string) []string {
	out := []string{}
	for _, a := range argv {
		if a != "" {
			out = append(out, shellWord(a))
		}
	}
	return out
}

func TestOpenFallsBackToTheTranscript(t *testing.T) {
	fakeHarnesses(t)
	f := fakeRex(t)
	f.sessions = append(f.sessions, "army")
	t.Setenv("REX_SESSION", "army")
	s, h := fixture(t)
	file := filepath.Join(t.TempDir(), "transcript.jsonl")
	must(t, os.WriteFile(file, []byte("{}\n"), 0o600))
	endedRun(t, s, h, "", "", func(a *mission.Attempt) { a.SessionFile = file })
	v, e := s.Open(h, "S01", "", false)
	must(t, e)
	line, _ := windowLine(t, f)
	if v.Action != "transcript" || line != "exec env "+strings.Join(ledger.ShellWords(ledger.StateEnv(s.Files.VaultPath())), " ")+" less "+file {
		t.Fatalf("a run without a resumable session opens its transcript: %+v %s", v, line)
	}
}

func TestOpenPrintsTheCommandForAnotherMachine(t *testing.T) {
	fakeHarnesses(t)
	f := fakeRex(t)
	s, h := fixture(t)
	a := endedRun(t, s, h, "claude", "sess-1", func(a *mission.Attempt) { a.Machine = "studio" })
	v, e := s.Open(h, "S01", "", false)
	must(t, e)
	if v.Action != "remote" || v.Command != "ssh studio mission open "+h+" S01 "+a.ID || len(f.calls) != 0 {
		t.Fatalf("a foreign run prints its command and touches no seat: %+v %v", v, f.calls)
	}
}

func TestOpenOutsideRexPrintsTheResumeCommand(t *testing.T) {
	fakeHarnesses(t)
	s, h := fixture(t)
	endedRun(t, s, h, "claude", "x-1", nil)
	v, e := s.Open(h, "S01", "", false)
	must(t, e)
	if v.Action != "print" || v.Command != "claude --resume x-1" {
		t.Fatalf("outside rex open prints the command: %+v", v)
	}
}
