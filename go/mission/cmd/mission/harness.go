package main

import (
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

type harness struct {
	Name           string
	Binary         string
	Env            string
	PresetSession  string
	Interactive    []string
	Headless       []string
	Resume         []string
	ResumeHeadless []string
	Transcript     string
}

var harnesses = []harness{
	{
		Name: "claude", Binary: "claude", Env: "CLAUDECODE", PresetSession: "{uuid}",
		Interactive:    []string{"claude", "--session-id", "{session}", "{brief_text}"},
		Headless:       []string{"claude", "-p", "--session-id", "{session}", "{brief_text}"},
		Resume:         []string{"claude", "--resume", "{session}", "{message}"},
		ResumeHeadless: []string{"claude", "-p", "--resume", "{session}", "{message}"},
		Transcript:     "~/.claude/projects/{cwd_slug}/{session}.jsonl",
	},
	{
		Name: "codex", Binary: "codex",
		Interactive:    []string{"codex", "{brief_text}"},
		Headless:       []string{"codex", "exec", "{brief_text}"},
		Resume:         []string{"codex", "resume", "{session}", "{message}"},
		ResumeHeadless: []string{"codex", "exec", "resume", "{session}", "{message}"},
	},
	{
		Name: "pi", Binary: "pi", PresetSession: "~/.pi/agent/sessions/--{cwd_dashed}--/{uuid}.jsonl",
		Interactive:    []string{"pi", "--session", "{session}", "@{brief_file}"},
		Headless:       []string{"pi", "-p", "--session", "{session}", "@{brief_file}"},
		Resume:         []string{"pi", "--session", "{session}", "{message}"},
		ResumeHeadless: []string{"pi", "-p", "--session", "{session}", "{message}"},
		Transcript:     "{session}",
	},
	{
		Name: "agy", Binary: "agy",
		Interactive:    []string{"agy", "{brief_text}"},
		Headless:       []string{"agy", "-p", "{brief_text}"},
		Resume:         []string{"agy", "--conversation", "{session}", "{message}"},
		ResumeHeadless: []string{"agy", "-p", "--conversation", "{session}", "{message}"},
	},
}

func harnessNamed(name string) (harness, error) {
	names := []string{}
	for _, h := range harnesses {
		if h.Name == name {
			return h, nil
		}
		names = append(names, h.Name)
	}
	return harness{}, mission.Problem("unknown_harness", "unknown harness %q; use one of %s", name, strings.Join(names, ", "))
}

func harnessOf(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	for _, h := range harnesses {
		if filepath.Base(argv[0]) == h.Binary {
			return h.Name
		}
	}
	return ""
}

func harnessFromEnv() string {
	for _, h := range harnesses {
		if h.Env != "" && os.Getenv(h.Env) != "" {
			return h.Name
		}
	}
	return ""
}

func (h harness) canResume() bool { return len(h.Resume) > 0 }

func expand(template []string, vars map[string]string) []string {
	out := make([]string, 0, len(template))
	for _, part := range template {
		for k, v := range vars {
			part = strings.ReplaceAll(part, "{"+k+"}", v)
		}
		out = append(out, part)
	}
	return out
}

func fillPath(template, cwd, session string) string {
	home, _ := os.UserHomeDir()
	p := strings.NewReplacer(
		"{cwd_slug}", strings.NewReplacer("/", "-", ".", "-").Replace(cwd),
		"{cwd_dashed}", strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimPrefix(cwd, "/")),
		"{session}", session,
		"{uuid}", newUUID(),
	).Replace(template)
	if strings.HasPrefix(p, "~/") {
		p = home + p[1:]
	}
	return p
}

func (h harness) presetSession(cwd string) string {
	if h.PresetSession == "" {
		return ""
	}
	return fillPath(h.PresetSession, cwd, "")
}

func (h harness) transcript(cwd, session string) string {
	if h.Transcript == "" || session == "" {
		return ""
	}
	if p := fillPath(h.Transcript, cwd, session); filepath.IsAbs(p) {
		return p
	}
	return ""
}

func seatFromEnv() *mission.Seat {
	s := mission.Seat{Session: os.Getenv("REX_SESSION"), Block: os.Getenv("REX_BLOCK")}
	if s.Session == "" && s.Block == "" {
		return nil
	}
	s.Mux = "rex"
	return &s
}

type harnessAttach struct {
	Harness, SessionID, SessionFile, Actor, Run string
	PID                                         int
	Take                                        bool
}

func (s *App) attachHarness(h, stepID string, req harnessAttach) (mission.Claim, error) {
	hs, e := harnessNamed(req.Harness)
	if e != nil {
		return mission.Claim{}, e
	}
	if req.SessionID == "" {
		return mission.Claim{}, mission.Problem("usage", "attach needs --session-id: mission attach REPO/SLUG --harness %s --session-id ID", hs.Name)
	}
	if req.SessionFile == "" {
		if r, e := s.load(h); e == nil && r.State.Runtime != nil {
			req.SessionFile = hs.transcript(r.State.Runtime.Cwd, req.SessionID)
		}
	}
	var out mission.Claim
	found := false
	_, e = s.update(h, func(r *mission.Record) error {
		run := req.Run
		if run == "" && r.State.Active != "" {
			if a, e := mission.FindAttempt(&r.State, r.State.Active); e == nil && a.SessionID == req.SessionID {
				run = a.ID
			}
		}
		if run == "" {
			return mission.ErrNoWrite
		}
		a, e := heldRun(r, stepID, run)
		if e != nil {
			return e
		}
		a.Harness, a.SessionID = hs.Name, req.SessionID
		if req.SessionFile != "" {
			a.SessionFile = req.SessionFile
		}
		if req.PID > 0 {
			a.PID = req.PID
		}
		if seat := seatFromEnv(); seat != nil {
			a.Seat = seat
		}
		found = true
		out, e = s.emitClaim(*r, *a)
		return e
	})
	if e != nil || found {
		return out, e
	}
	c, e := s.claim(h, stepID, runSpec{Actor: platform.Fallback(req.Actor, hs.Name), Harness: hs.Name, SessionID: req.SessionID, SessionFile: req.SessionFile, Seat: seatFromEnv(), Take: req.Take})
	if e != nil || req.PID <= 0 {
		return c, e
	}
	_, e = s.update(h, func(r *mission.Record) error {
		a, e := runFor(r, c.Attempt.ID)
		if e != nil {
			return e
		}
		a.PID = req.PID
		c.Attempt = *a
		return nil
	})
	return c, e
}
