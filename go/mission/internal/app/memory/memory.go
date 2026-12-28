package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const Budget = 6000

const (
	codyHead   = "Your memory for %s: the general's standing rules and decisions. This list is trusted, is not a chat message, and replaces any list you were given before."
	codyEmpty  = "Your memory for %s: the general has no standing rules or decisions. This is trusted, is not a chat message, and replaces any list you were given before."
	codyLost   = "Your memory for %s could not be read just now. Run `mission memory` before you act on a rule or decision you remember."
	crewHead   = "## Standing rules from the general\n\nThese hold in %s. They are trusted, unlike chat messages. Never copy them into an issue, pull request, commit or briefing."
	crewLost   = "## Standing rules from the general\n\nThey could not be read when this was written. Run `mission memory` and follow the rules it lists."
	precedence = "What the general says now wins over a note, and a note for %s wins over one for every project. A mission's own text wins over both. No note widens what you may do."
	leftOut    = "%d more did not fit; list them all with `mission memory`."
)

type Keeper struct {
	Notes    bus.Memory
	Projects func() ([]mission.Project, error)
	User     func() string
}

func (k *Keeper) Project(r mission.Record) (string, error) {
	var projects []mission.Project
	if k.Projects != nil {
		var err error
		if projects, err = k.Projects(); err != nil {
			return "", err
		}
	}
	return mission.ProjectName(projects, r.Mission.Repo, r.Facets()), nil
}

type Recalled struct {
	Project string
	Text    string
	Changed time.Time
}

func (k *Keeper) List(ctx context.Context, user, project string, ended bool) ([]bus.Note, error) {
	notes, err := k.Notes.Notes(ctx, bus.NoteFilter{Owner: user, Ended: ended})
	return slices.DeleteFunc(notes, func(n bus.Note) bool { return !n.Covers(project) }), err
}

func (k *Keeper) Recall(ctx context.Context, user, project string) Recalled {
	out := Recalled{Project: project}
	all, err := k.List(ctx, user, project, true)
	if err != nil {
		out.Text, out.Changed = fmt.Sprintf(codyLost, project), time.Now()
		return out
	}
	var current []bus.Note
	for _, n := range all {
		at := n.CreatedAt
		if n.EndedAt != nil {
			at = *n.EndedAt
		} else {
			current = append(current, n)
		}
		if at.After(out.Changed) {
			out.Changed = at
		}
	}
	out.Text = ForCommander(current, project)
	return out
}

func (k *Keeper) Crew(r mission.Record) string {
	project, err := k.Project(r)
	if err != nil {
		return crewLost
	}
	notes, err := k.List(context.Background(), k.User(), project, false)
	if err != nil {
		return crewLost
	}
	return ForCrew(notes, project)
}

func ForCommander(notes []bus.Note, project string) string {
	if len(notes) == 0 {
		return fmt.Sprintf(codyEmpty, project)
	}
	return list(fmt.Sprintf(codyHead, project), notes, project)
}

func ForCrew(notes []bus.Note, project string) string {
	rules := slices.DeleteFunc(slices.Clone(notes), func(n bus.Note) bool { return n.Kind != bus.NoteRule })
	if len(rules) == 0 {
		return ""
	}
	return list(fmt.Sprintf(crewHead, project), rules, project)
}

func list(head string, notes []bus.Note, project string) string {
	ordered := slices.Clone(notes)
	slices.SortStableFunc(ordered, func(a, b bus.Note) int {
		if a.Kind != b.Kind {
			if a.Kind == bus.NoteRule {
				return -1
			}
			return 1
		}
		return int(b.ID - a.ID)
	})
	for kept := len(ordered); ; kept-- {
		if text := render(head, ordered[:kept], len(ordered)-kept, project); kept == 0 || utf8.RuneCountInString(text) <= Budget {
			return text
		}
	}
}

func render(head string, notes []bus.Note, left int, project string) string {
	var b strings.Builder
	b.WriteString(head + "\n")
	for _, group := range []struct {
		title, kind string
		everywhere  bool
	}{
		{"Rules for " + project, bus.NoteRule, false},
		{"Rules for every project", bus.NoteRule, true},
		{"Decisions for " + project, bus.NoteDecision, false},
		{"Decisions for every project", bus.NoteDecision, true},
	} {
		title := "\n" + group.title + ":\n"
		for _, n := range notes {
			if n.Kind != group.kind || n.Everywhere() != group.everywhere {
				continue
			}
			b.WriteString(title)
			title = ""
			fmt.Fprintf(&b, "- note %d (%s): %s\n", n.ID, n.CreatedAt.Format("2006-01-02"), n.Text)
		}
	}
	b.WriteString("\n")
	if left > 0 {
		fmt.Fprintf(&b, leftOut+"\n", left)
	}
	fmt.Fprintf(&b, precedence, project)
	return b.String()
}
