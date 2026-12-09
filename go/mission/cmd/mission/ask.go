package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

var askKinds = map[string]bool{"blocked": true, "question": true, "decision": true}

const askKindDefault = "blocked"

type Ask struct {
	ID          string `json:"id"`
	Handle      string `json:"handle"`
	Step        string `json:"step,omitempty"`
	Attempt     string `json:"attempt,omitempty"`
	Kind        string `json:"kind"`
	Text        string `json:"text"`
	At          string `json:"at"`
	DeliveredAt string `json:"delivered_at,omitempty"`
	DeliveredTo string `json:"delivered_to,omitempty"`
}

type askFile struct {
	Ask
	Path string `json:"path"`
}

type askListing struct {
	Handle    string    `json:"handle"`
	Pending   []askFile `json:"pending"`
	Delivered []askFile `json:"delivered"`
}

type askInput struct {
	Text    string
	Step    string
	Attempt string
	Kind    string
}

func (s *App) ask(h string, in askInput) (askFile, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return askFile{}, mission.Problem("usage", "mission ask needs one question:\n  mission ask %s --text QUESTION [--step S01] [--kind blocked|question|decision]", h)
	}
	kind := in.Kind
	if kind == "" {
		kind = askKindDefault
	}
	if !askKinds[kind] {
		return askFile{}, mission.Problem("usage", "ask kind must be blocked, question, or decision")
	}
	if in.Step != "" && !regexp.MustCompile(`^S[0-9]{2,}$`).MatchString(in.Step) {
		return askFile{}, mission.Problem("usage", "step must be an S01-style step ID")
	}
	r, e := s.load(h)
	if e != nil {
		return askFile{}, e
	}
	if r.State.Status == closedStatus {
		return askFile{}, mission.Problem("closed_mission", "mission %s is closed; start a new mission with:\n  mission create %s/NAME --file BRIEF", r.Handle, r.Mission.Repo)
	}
	now := time.Now().UTC()
	ask := Ask{ID: mission.UID("ask-"), Handle: h, Step: in.Step, Attempt: in.Attempt, Kind: kind, Text: text, At: now.Format(time.RFC3339Nano)}
	name := now.Format("20060102T150405.000000000Z") + "-" + ask.ID + ".json"
	p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, "asks", name)
	if e != nil {
		return askFile{}, e
	}
	b, e := json.MarshalIndent(ask, "", "  ")
	if e != nil {
		return askFile{}, e
	}
	if e = platform.AtomicWrite(p, append(b, '\n')); e != nil {
		return askFile{}, e
	}
	return askFile{Ask: ask, Path: p}, nil
}

func (s *App) askCount(r mission.Record) int {
	d, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, "asks")
	if e != nil {
		return 0
	}
	ents, e := os.ReadDir(d)
	if e != nil {
		return 0
	}
	n := 0
	for _, ent := range ents {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		b, e := os.ReadFile(filepath.Join(d, ent.Name()))
		if e != nil {
			continue
		}
		var ask Ask
		if json.Unmarshal(b, &ask) != nil || ask.DeliveredAt != "" {
			continue
		}
		n++
	}
	return n
}

func (s *App) asks(h string) (askListing, error) {
	r, e := s.load(h)
	if e != nil {
		return askListing{}, e
	}
	d, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, "asks")
	if e != nil {
		return askListing{}, e
	}
	out := askListing{Handle: h, Pending: []askFile{}, Delivered: []askFile{}}
	ents, e := os.ReadDir(d)
	if os.IsNotExist(e) {
		return out, nil
	}
	if e != nil {
		return out, e
	}
	for _, ent := range ents {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		p := filepath.Join(d, ent.Name())
		b, e := os.ReadFile(p)
		if e != nil {
			return out, e
		}
		var ask Ask
		if e = json.Unmarshal(b, &ask); e != nil {
			return out, mission.Problem("invalid_ask", "ask file %s cannot be read: %v", p, e)
		}
		f := askFile{Ask: ask, Path: p}
		if ask.DeliveredAt == "" {
			out.Pending = append(out.Pending, f)
		} else {
			out.Delivered = append(out.Delivered, f)
		}
	}
	oldest := func(list []askFile) {
		sort.SliceStable(list, func(i, j int) bool { return filepath.Base(list[i].Path) < filepath.Base(list[j].Path) })
	}
	oldest(out.Pending)
	oldest(out.Delivered)
	return out, nil
}
