package dispatch

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/chats"
	"mission.local/prototype/internal/app/memory"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type memoryDesk struct {
	*dispatchFixture
	dirs map[string]string
}

func newMemoryDesk(t *testing.T) *memoryDesk {
	f := newDispatchFixture(t, "commander", "captain-demo")
	d := &memoryDesk{f, map[string]string{"dotfiles": t.TempDir(), "ops": t.TempDir()}}
	var repos []mission.Repo
	for slug, dir := range d.dirs {
		repos = append(repos, mission.Repo{Slug: slug, Bindings: map[string]string{"here": dir}})
	}
	projects := func() ([]mission.Project, error) {
		return []mission.Project{{Name: "Battlefront", Repo: "dotfiles"}}, nil
	}
	f.memory = chats.Chats{Repos: func() ([]mission.Repo, error) { return repos, nil }, Machine: "here",
		Memory: &memory.Keeper{Notes: f.store, Projects: projects}, Homes: &seat.Homes{Projects: projects}}
	return d
}

func (d *memoryDesk) keep(project, kind, text string) bus.Note {
	d.t.Helper()
	n, err := d.store.Remember(context.Background(), bus.NoteInput{Actor: "aviral", Project: project, Kind: kind, Text: text})
	must(d.t, err)
	return n
}

func (d *memoryDesk) prompts() []string {
	out := d.briefs()
	for _, r := range d.runs() {
		out = append(out, r.argv[len(r.argv)-1])
	}
	return out
}

func (d *memoryDesk) brief(target, text string) string {
	d.t.Helper()
	before := d.prompts()
	d.say(target, text)
	d.once()
	for _, p := range d.prompts() {
		if !slices.Contains(before, p) && strings.Contains(p, text) {
			return p
		}
	}
	d.t.Fatalf("no turn was asked %q", text)
	return ""
}

func TestTheCommanderReadsItsProjectsNotesAndTheGeneralOnes(t *testing.T) {
	d := newMemoryDesk(t)
	d.keep("", bus.NoteRule, "Squash every merge.")
	d.keep("Battlefront", bus.NoteRule, "Record every PR.")
	d.keep("Battlefront", bus.NoteDecision, "The bus stays on the homelab.")
	d.keep("ops", bus.NoteDecision, "Deploy at noon.")
	letters := make(chan Letter, 2)
	cody := &fakeCody{tab: Tab{Spool: filepath.Join(t.TempDir(), "spool"), Session: "/s/commander.jsonl"}}
	cody.reads(t, letters)
	for project, own := range map[string][2]string{"dotfiles": {"Record every PR.|The bus stays on the homelab.", "Deploy at noon."}, "ops": {"Deploy at noon.", "Record every PR.|homelab"}} {
		d.cfg.Cwd = d.dirs[project]
		d.cody = cody
		d.say("commander", "what is running in "+project+"?")
		d.once()
		d.cody = nil
		for place, text := range map[string]string{"tab": (<-letters).Memory, "headless": d.brief("general", "@commander hello from "+project)} {
			if !strings.Contains(text, "Squash every merge.") {
				t.Errorf("%s in %s misses the general rule:\n%s", place, project, text)
			}
			for _, want := range strings.Split(own[0], "|") {
				if !strings.Contains(text, want) {
					t.Errorf("%s in %s misses %q", place, project, want)
				}
			}
			for _, other := range strings.Split(own[1], "|") {
				if strings.Contains(text, other) {
					t.Errorf("%s in %s shows another project's %q", place, project, other)
				}
			}
		}
	}
}

func TestAProjectsChatCarriesThatProjectsNotes(t *testing.T) {
	d := newMemoryDesk(t)
	d.cfg.Cwd = d.dirs["ops"]
	d.keep("Battlefront", bus.NoteRule, "Record every PR.")
	d.keep("ops", bus.NoteRule, "Deploy at noon.")
	if brief := d.brief(bus.CommanderChat("Battlefront"), "what is running?"); !strings.Contains(brief, "Record every PR.") || strings.Contains(brief, "Deploy at noon.") {
		t.Fatalf("the project's chat got the notes of the folder's project:\n%s", brief)
	}
}

func TestAHeadlessCommanderHearsItsNotesAgainOnlyWhenTheyChange(t *testing.T) {
	d := newMemoryDesk(t)
	d.cfg.Cwd = d.dirs["dotfiles"]
	rule := d.keep("Battlefront", bus.NoteRule, "Record every PR.")
	root := d.say("general", "@commander one")
	d.once()
	thread := strconv.FormatInt(root.ID, 10)
	if first := d.briefs()[0]; !strings.Contains(first, "Record every PR.") {
		t.Fatalf("a new session starts without its notes:\n%s", first)
	}
	if again := d.brief(thread, "@commander two"); strings.Contains(again, "Your memory for") {
		t.Fatalf("unchanged notes were sent again:\n%s", again)
	}
	d.keep("", bus.NoteRule, "Squash every merge.")
	if changed := d.brief(thread, "@commander three"); !strings.Contains(changed, "Squash every merge.") || !strings.Contains(changed, "Record every PR.") {
		t.Fatalf("a new note was not sent:\n%s", changed)
	}
	if again := d.brief(thread, "@commander four"); strings.Contains(again, "Your memory for") {
		t.Fatalf("unchanged notes were sent again:\n%s", again)
	}
	_, err := d.store.Forget(context.Background(), bus.ForgetInput{Actor: "aviral", ID: rule.ID})
	must(t, err)
	if gone := d.brief(thread, "@commander five"); !strings.Contains(gone, "Your memory for Battlefront") || strings.Contains(gone, "Record every PR.") {
		t.Fatalf("a removed note is still followed:\n%s", gone)
	}
}

func TestOnlyTheCommanderIsSentTheNotes(t *testing.T) {
	d := newMemoryDesk(t)
	d.keep("", bus.NoteRule, "Squash every merge.")
	if brief := d.brief("general", "@captain-demo hello"); strings.Contains(brief, "Squash every merge.") {
		t.Fatalf("a captain's chat turn carries the commander's memory:\n%s", brief)
	}
}

func TestAReportFollowsItsProjectsNotes(t *testing.T) {
	d := newMemoryDesk(t)
	d.keep("Battlefront", bus.NoteRule, "Report in one line.")
	d.keep("ops", bus.NoteRule, "Deploy at noon.")
	letters := make(chan Letter, 1)
	cody := &fakeCody{tab: Tab{Spool: filepath.Join(t.TempDir(), "spool"), Session: "/s/commander.jsonl"}}
	cody.reads(t, letters)
	d.cody = cody
	d.event("Battlefront", "dotfiles/login", bus.ReportSucceeded)
	d.minutePasses()
	d.once()
	tab := <-letters
	d.cody = nil
	d.event("Battlefront", "dotfiles/search", bus.ReportSucceeded)
	d.minutePasses()
	d.once()
	for place, text := range map[string]string{"tab": tab.Memory, "headless": strings.Join(d.prompts(), "\n")} {
		if !strings.Contains(text, "Report in one line.") || strings.Contains(text, "Deploy at noon.") {
			t.Errorf("%s: the report's request has the wrong notes:\n%s", place, text)
		}
	}
}
