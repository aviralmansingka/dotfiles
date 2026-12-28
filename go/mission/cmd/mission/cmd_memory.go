package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const memoryUsage = "mission memory [--project NAME], memory add TEXT [--source MESSAGE] [--decision] [--project NAME | --everywhere] [--replaces N], memory rm N [--source MESSAGE] or memory history"

type memoryList struct {
	Project string     `json:"project"`
	Notes   []bus.Note `json:"notes"`
}

func (l memoryList) lines() []string {
	if len(l.Notes) == 0 {
		return []string{"no notes for " + l.Project}
	}
	var out []string
	for _, n := range l.Notes {
		out = append(out, noteLine(n))
	}
	return out
}

func noteLine(n bus.Note) string {
	parts := []string{fmt.Sprintf("note %d", n.ID), n.Kind, cmp.Or(n.Project, "every project"), n.CreatedAt.Local().Format("2006-01-02")}
	if n.Source != 0 {
		parts = append(parts, fmt.Sprintf("from #%d", n.Source))
	}
	if n.Replaces != 0 {
		parts = append(parts, fmt.Sprintf("replaced note %d", n.Replaces))
	}
	if n.EndedAt != nil {
		parts = append(parts, "ended "+n.EndedAt.Local().Format("2006-01-02"))
	}
	return strings.Join(parts, " · ") + ": " + n.Text
}

func cmdMemory(a Args, s *app) (any, error) {
	if s.Notes == nil {
		return nil, mission.Problem("unsupported", "this bus keeps no notes")
	}
	actor, err := ledger.Actor(busProfile(a))
	if err != nil {
		return nil, err
	}
	source, err := countFlag(a, "source")
	if err != nil {
		return nil, err
	}
	replaces, err := countFlag(a, "replaces")
	if err != nil {
		return nil, err
	}
	if a.Has("everywhere") && a.Has("project") {
		return nil, mission.Problem("usage", "pass --project or --everywhere, not both")
	}
	verb, ctx := a.At(1), context.Background()
	if verb != "add" && (a.Has("everywhere") || a.Has("decision") || replaces != 0) {
		return nil, mission.Problem("usage", "--everywhere, --decision and --replaces go with memory add")
	}
	switch {
	case verb == "add" && len(a.Pos) == 3:
		in := bus.NoteInput{Actor: actor, Kind: bus.NoteRule, Text: a.At(2), Source: source, Replaces: replaces}
		if a.Has("decision") {
			in.Kind = bus.NoteDecision
		}
		if !a.Has("everywhere") {
			if in.Project, err = s.memoryProject(a, actor); err != nil {
				return nil, err
			}
		}
		n, err := s.Notes.Remember(ctx, in)
		return n, ledger.BusError(err)
	case verb == "rm" && len(a.Pos) == 3:
		id, err := strconv.ParseInt(a.At(2), 10, 64)
		if err != nil || id <= 0 {
			return nil, mission.Problem("usage", "memory rm needs a note's number from mission memory")
		}
		in := bus.ForgetInput{Actor: actor, ID: id, Source: source}
		if bus.IsAgent(actor) || a.Has("project") {
			if in.Project, err = s.memoryProject(a, actor); err != nil {
				return nil, err
			}
		}
		n, err := s.Notes.Forget(ctx, in)
		return n, ledger.BusError(err)
	case len(a.Pos) == 1 || len(a.Pos) == 2 && (verb == "list" || verb == "history"):
		project, err := s.memoryProject(a, actor)
		if err != nil {
			return nil, err
		}
		notes, err := s.memory().List(ctx, ledger.User(), project, verb == "history")
		return memoryList{Project: project, Notes: notes}, ledger.BusError(err)
	}
	return nil, mission.Problem("usage", "use %s", memoryUsage)
}

func countFlag(a Args, name string) (int64, error) {
	if !a.Has(name) {
		return 0, nil
	}
	n, err := strconv.ParseInt(a.Get(name), 10, 64)
	if err != nil || n <= 0 {
		return 0, mission.Problem("usage", "--%s must be a number", name)
	}
	return n, nil
}

func (s *app) memoryProject(a Args, actor string) (string, error) {
	named, own := a.Get("project"), os.Getenv("MISSION_PROJECT")
	if own != "" && bus.IsCommander(actor) {
		if named != "" && !strings.EqualFold(named, own) {
			return "", mission.Problem("forbidden", "this chat belongs to %s; notes for %s are kept in its own chat", own, named)
		}
		return own, nil
	}
	repos, err := s.Store.Repos()
	if err != nil {
		return "", err
	}
	projects, err := s.projects()
	if err != nil {
		return "", err
	}
	if named != "" {
		for _, p := range projects {
			if strings.EqualFold(p.Name, named) {
				return p.Name, nil
			}
		}
		if i := slices.IndexFunc(repos, func(r mission.Repo) bool { return strings.EqualFold(r.Slug, named) }); i >= 0 {
			return mission.ProjectName(projects, repos[i].Slug, nil), nil
		}
		return "", mission.Problem("not_found", "no project %s; see mission project list and mission repo list", named)
	}
	if h := os.Getenv("MISSION_HANDLE"); h != "" {
		return s.chats().Project("m/"+h, "")
	}
	if own != "" {
		return own, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	project, err := s.chats().Project("", cwd)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(projects, func(p mission.Project) bool { return p.Name == project }) &&
		!slices.ContainsFunc(repos, func(r mission.Repo) bool { return r.Slug == project }) {
		return "", mission.Problem("usage", "this folder is no registered checkout; pass --project NAME, or --everywhere to add for every project")
	}
	return project, nil
}
