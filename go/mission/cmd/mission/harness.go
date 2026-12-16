package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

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
	Model          []string
	Transcript     string
	DecisionReply  string
}

var harnesses = []harness{
	{
		Name: "claude", Binary: "claude", Env: "CLAUDECODE", PresetSession: "{uuid}",
		Interactive:    []string{"claude", "--session-id", "{session}", "{brief_text}"},
		Headless:       []string{"claude", "-p", "--session-id", "{session}", "{brief_text}"},
		Resume:         []string{"claude", "--resume", "{session}", "{message}"},
		ResumeHeadless: []string{"claude", "-p", "--resume", "{session}", "{message}"},
		Model:          []string{"--model", "{model}"},
		Transcript:     "~/.claude/projects/{cwd_slug}/{session}.jsonl",
	},
	{
		Name: "pi", Binary: "pi", PresetSession: "~/.pi/agent/sessions/--{cwd_dashed}--/{uuid}.jsonl",
		Interactive:    []string{"pi", "--session", "{session}", "@{brief_file}"},
		Headless:       []string{"pi", "-p", "--session", "{session}", "@{brief_file}"},
		Resume:         []string{"pi", "--session", "{session}", "{message}"},
		ResumeHeadless: []string{"pi", "-p", "--session", "{session}", "{message}"},
		Model:          []string{"--model", "{model}"},
		Transcript:     "{session}",
		DecisionReply:  "After you ask for a decision, keep working on anything unblocked. The reply arrives in this Pi session automatically. Do not poll or wait for the reply.",
	},
	{
		Name: "codex", Binary: "codex", Env: "CODEX_THREAD_ID",
		Interactive:    []string{"codex", "{brief_text}"},
		Headless:       []string{"codex", "exec", "{brief_text}"},
		Resume:         []string{"codex", "resume", "{session}", "{message}"},
		ResumeHeadless: []string{"codex", "exec", "resume", "{session}", "{message}"},
		Model:          []string{"--model", "{model}"},
		Transcript:     "~/.codex/sessions/*/*/*/rollout-*-{session}.jsonl",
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

func (h harness) withModel(argv []string, model string) []string {
	if model == "" || len(argv) == 0 {
		return argv
	}
	return append(append([]string{argv[0]}, expand(h.Model, map[string]string{"model": model})...), argv[1:]...)
}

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
	p := fillPath(h.Transcript, cwd, session)
	if !filepath.IsAbs(p) {
		return ""
	}
	if strings.Contains(p, "*") {
		matches, _ := filepath.Glob(p)
		if len(matches) == 0 {
			return ""
		}
		return matches[len(matches)-1]
	}
	return p
}

func (h harness) discoverSession(cwd string, since time.Time) (id, file string) {
	if h.PresetSession != "" || !strings.Contains(h.Transcript, "*") {
		return "", ""
	}
	matches, _ := filepath.Glob(fillPath(h.Transcript, cwd, "*"))
	for i := len(matches) - 1; i >= 0; i-- {
		if info, e := os.Stat(matches[i]); e != nil || info.ModTime().Before(since) {
			continue
		}
		if meta := rolloutMeta(matches[i]); meta.ID != "" && sameDir(meta.Cwd, cwd) {
			return meta.ID, matches[i]
		}
	}
	return "", ""
}

type sessionMeta struct{ ID, Cwd string }

func rolloutMeta(path string) sessionMeta {
	f, e := os.Open(path)
	if e != nil {
		return sessionMeta{}
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadBytes('\n')
	var head struct {
		Type    string      `json:"type"`
		Payload sessionMeta `json:"payload"`
	}
	if json.Unmarshal(line, &head) != nil || head.Type != "session_meta" {
		return sessionMeta{}
	}
	return head.Payload
}

func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	ra, ea := filepath.EvalSymlinks(a)
	rb, eb := filepath.EvalSymlinks(b)
	return ea == nil && eb == nil && ra == rb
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
