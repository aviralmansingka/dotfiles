package harness

import (
	"bufio"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type Harness struct {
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
	Latest         string
	Guidance       string
}

var Harnesses = []Harness{
	{
		Name: "claude", Binary: "claude", Env: "CLAUDECODE", PresetSession: "{uuid}",
		Interactive:    []string{"claude", "--session-id", "{session}", "{brief_text}"},
		Headless:       []string{"claude", "-p", "--permission-mode", "auto", "--session-id", "{session}", "{brief_text}"},
		Resume:         []string{"claude", "--resume", "{session}", "{message}"},
		ResumeHeadless: []string{"claude", "-p", "--permission-mode", "auto", "--resume", "{session}", "{message}"},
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
		Guidance:       "After you ask for a decision, keep working on anything unblocked. The reply arrives in this Pi session automatically. Do not poll or wait for the reply.",
	},
	{
		Name: "codex", Binary: "codex", Env: "CODEX_THREAD_ID",
		Interactive:    []string{"codex", "--approve-for-me", "{brief_text}"},
		Headless:       []string{"codex", "exec", "--approve-for-me", "{brief_text}"},
		Resume:         []string{"codex", "resume", "--approve-for-me", "{session}", "{message}"},
		ResumeHeadless: []string{"codex", "exec", "--approve-for-me", "resume", "{session}", "{message}"},
		Model:          []string{"--model", "{model}"},
		Transcript:     "~/.codex/sessions/*/*/*/rollout-*-{session}.jsonl",
	},
	{
		Name: "agy", Binary: "agy",
		Interactive:    []string{"agy", "--mode", "accept-edits", "-i", "{brief_text}"},
		Headless:       []string{"agy", "--mode", "accept-edits", "-p", "{brief_text}"},
		Resume:         []string{"agy", "--mode", "accept-edits", "--conversation", "{session}", "-i", "{message}"},
		ResumeHeadless: []string{"agy", "--mode", "accept-edits", "--conversation", "{session}", "-p", "{message}"},
		Model:          []string{"--model", "{model}"},
		Transcript:     "~/.gemini/antigravity-cli/brain/{session}/.system_generated/logs/transcript_full.jsonl",
		Latest:         "~/.gemini/antigravity-cli/cache/last_conversations.json",
		Guidance:       agyGuidance,
	},
}

func Named(name string) (Harness, error) {
	names := []string{}
	for _, h := range Harnesses {
		if h.Name == name {
			return h, nil
		}
		names = append(names, h.Name)
	}
	return Harness{}, mission.Problem("unknown_harness", "unknown harness %q; use one of %s", name, strings.Join(names, ", "))
}

func Of(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	for _, h := range Harnesses {
		if filepath.Base(argv[0]) == h.Binary {
			return h.Name
		}
	}
	return ""
}

func (h Harness) CanResume() bool { return len(h.Resume) > 0 }

func (h Harness) WithModel(argv []string, model string) []string {
	if model == "" {
		return argv
	}
	return WithArgs(argv, Expand(h.Model, map[string]string{"model": model})...)
}

func WithArgs(argv []string, args ...string) []string {
	if len(argv) == 0 {
		return argv
	}
	return append(append([]string{argv[0]}, args...), argv[1:]...)
}

func (h Harness) Reopen(session string) []string {
	argv := h.Resume[:len(h.Resume)-1]
	if strings.HasPrefix(argv[len(argv)-1], "-") {
		argv = argv[:len(argv)-1]
	}
	return Expand(argv, map[string]string{"session": session})
}

func Expand(template []string, vars map[string]string) []string {
	out := make([]string, 0, len(template))
	for _, part := range template {
		for k, v := range vars {
			part = strings.ReplaceAll(part, "{"+k+"}", v)
		}
		out = append(out, part)
	}
	return out
}

var notAlphanumeric = regexp.MustCompile(`[^a-zA-Z0-9]`)

func fillPath(template, cwd, session string) string {
	home, _ := os.UserHomeDir()
	p := strings.NewReplacer(
		"{cwd_slug}", notAlphanumeric.ReplaceAllString(cwd, "-"),
		"{cwd_dashed}", strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimPrefix(cwd, "/")),
		"{session}", session,
		"{uuid}", newUUID(),
	).Replace(template)
	if strings.HasPrefix(p, "~/") {
		p = home + p[1:]
	}
	return p
}

func (h Harness) NewSession(cwd string) string {
	if h.PresetSession == "" {
		return ""
	}
	return fillPath(h.PresetSession, cwd, "")
}

func (h Harness) SessionIsFile() bool { return h.Transcript == "{session}" }

func (h Harness) SessionIn(cwd, session string) string {
	if !h.SessionIsFile() || !filepath.IsAbs(session) {
		return session
	}
	return filepath.Join(filepath.Dir(h.NewSession(cwd)), filepath.Base(session))
}

func (h Harness) TranscriptPattern(cwd, session string) string {
	if h.Transcript == "" || session == "" {
		return ""
	}
	p := fillPath(h.Transcript, cwd, session)
	if !filepath.IsAbs(p) {
		return ""
	}
	return p
}

func (h Harness) TranscriptFile(cwd, session string) string {
	p := h.TranscriptPattern(cwd, session)
	if strings.Contains(p, "*") {
		matches, _ := filepath.Glob(p)
		if len(matches) == 0 {
			return ""
		}
		return matches[len(matches)-1]
	}
	return p
}

func (h Harness) DiscoverSession(cwd string, since time.Time) (id, file string) {
	if h.Latest != "" {
		return h.latestConversation(cwd, since)
	}
	if h.PresetSession != "" || !strings.Contains(h.Transcript, "*") {
		return "", ""
	}
	matches, _ := filepath.Glob(fillPath(h.Transcript, cwd, "*"))
	for i := len(matches) - 1; i >= 0; i-- {
		if info, e := os.Stat(matches[i]); e != nil || info.ModTime().Before(since.Add(-mtimeSlack)) {
			continue
		}
		if meta := rolloutMeta(matches[i]); meta.ID != "" && !meta.spawned() && sameDir(meta.Cwd, cwd) {
			return meta.ID, matches[i]
		}
	}
	return "", ""
}

func SessionWritten(a mission.Attempt) bool {
	if a.SessionFile == "" {
		return true
	}
	_, e := os.Stat(a.SessionFile)
	return e == nil
}

const mtimeSlack = time.Second

const quietExit = 30 * time.Minute

type sessionMeta struct {
	ID, Cwd      string
	ThreadSource string `json:"thread_source"`
	Parent       string `json:"parent_thread_id"`
}

func (m sessionMeta) spawned() bool {
	return m.Parent != "" || m.ThreadSource != "" && m.ThreadSource != "user"
}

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

func SeatFromEnv() *mission.Seat {
	s := mission.Seat{Session: os.Getenv("REX_SESSION"), Block: os.Getenv("REX_BLOCK")}
	if s.Session == "" && s.Block == "" {
		return nil
	}
	s.Mux = "rex"
	return &s
}

type Run struct {
	Step, Harness, Agent, Cwd string
	Model                     string
	Headless, Fresh, Take     bool
	Here, Resume              bool
	Extra                     []string
}

func Label(r mission.Record, step, key, fallback string) string {
	for _, st := range r.Mission.Steps {
		if st.ID == step {
			return cmp.Or(st.Labels[key], fallback)
		}
	}
	return fallback
}

func Persona(text string) string {
	text = strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if _, body, found := strings.Cut(rest, "\n---"); found {
			text = strings.TrimSpace(body)
		}
	}
	return text
}

func QuietExit() string {
	return "MISSION_QUIET_EXIT=" + strconv.Itoa(int(quietExit.Seconds()))
}

func newUUID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
