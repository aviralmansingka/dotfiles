package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

const (
	armySession     = "army"
	commanderWindow = "commander"
	captainPrefix   = "captain-"
)

const labelRoom = 32

const labelHash = 6

func seatLabel(prefix, slug string) string {
	var b strings.Builder
	b.WriteString(prefix)
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		}
	}
	out := b.String()
	if len(out) > labelRoom {
		d := sha256.Sum256([]byte(slug))
		room := labelRoom - len(prefix) - labelHash - 1
		tail := strings.TrimRight(out[len(prefix):], "-")
		if len(tail) > room {
			tail = strings.TrimRight(tail[:room], "-")
		}
		out = prefix + tail + "-" + hex.EncodeToString(d[:])[:labelHash]
	}
	if trimmed := strings.TrimRight(out, "-"); trimmed != "" {
		out = trimmed
	}
	return out
}

const captainBrief = `You are the captain of mission %[1]s, seated in its worktree as cwd for the whole mission. Before reading repository files, call mission with action=attach, handle=%[1]s, launch_id=%[2]s. Three duties, and no others: hold the claim for this mission and never edit repository files yourself; deploy a trooper for every step and judge the result through a trooper, not with your own hands; answer the commander in the %[3]s session. You are autonomous: inside those duties, decide and proceed without asking permission for each move. Deploy every trooper with the shared subagent tool and pass no session: the child floats in your own window in the %[3]s session, in this mission's worktree, and its result comes back to you. When a block needs the human, send one mission ask %[1]s --text "<full briefing>" --step <step-id> --kind blocked|question|decision. The text is a briefing, not a one-line question: state the block, what you already tried and what it showed, the options with their trade-offs, and the decision you need. Write that ask before you ask anything else: it is the record, and it reaches the commander when you have no watcher. Then, when a human answers in this session, put the same question in front of them with ask_user_question, so they can choose instead of decoding a paragraph. The menu is the fast path and the mission ask is the durable one; never treat an unanswered menu as sent. The commander answers with a few bullets that unblock you, and may also update the mission, its brief, its steps, or its checks from outside; then stop and keep this session for the answer. Your one write to the mission definition is a step or its checks through mission step edit; never rewrite the mission brief, and never reset a step to weaken a check. Stop at checkpoints; keep this session and worktree for later steps.`

func captainPrompt(h, launchID string) string {
	return fmt.Sprintf(captainBrief, h, launchID, armySession)
}

const captainLoadout = "mission,subagent,subagent_message,read,tool_search,ask_user_question"

func captainPi() string {
	if path, e := exec.LookPath("pi"); e == nil {
		if abs, e := filepath.Abs(path); e == nil {
			return abs
		}
		return path
	}
	if exe, e := os.Executable(); e == nil && strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe)) == "pi" {
		return exe
	}
	return "pi"
}

func captainArgv() []string { return []string{captainPi(), "--tools", captainLoadout} }

type Plan struct {
	Handle          string   `json:"handle"`
	Repo            string   `json:"repo"`
	Slug            string   `json:"slug"`
	Mux             string   `json:"mux"`
	Step            string   `json:"step,omitempty"`
	Session         string   `json:"session"`
	CommanderWindow string   `json:"commander_window"`
	CaptainWindow   string   `json:"captain_window"`
	Cwd             string   `json:"cwd"`
	Branch          string   `json:"branch"`
	CaptainArgv     []string `json:"captain_argv"`
	CaptainBrief    string   `json:"captain_brief"`
	Ack             string   `json:"ack"`
}

func ackToken(vault, h, branch string) string {
	d := sha256.Sum256([]byte(strings.Join([]string{"mission-ack", vault, h, branch}, "\x00")))
	return "ack-" + hex.EncodeToString(d[:8])
}

func (s *App) plan(h, mux, launchID string) (Plan, error) {
	r, e := s.load(h)
	if e != nil {
		return Plan{}, e
	}
	if e = requireOpen(r); e != nil {
		return Plan{}, e
	}
	b := r.State.Runtime
	if b == nil {
		return Plan{}, mission.Problem("worktree_required", "prepare the mission worktree first:\n  mission workspace %s", h)
	}
	if b.Machine != platform.Machine() {
		return Plan{}, mission.Problem("wrong_machine", "mission worktree is bound on %s", b.Machine)
	}
	if _, e = os.Stat(b.Cwd); e != nil {
		return Plan{}, mission.Problem("worktree_missing", "mission worktree %s is missing; revive it with:\n  mission workspace %s", b.Cwd, h)
	}
	step := ""
	if next, e := mission.NextStep(r.Mission, r.State); e == nil {
		step = next.ID
	}
	ack := ackToken(s.Repo.VaultPath(), h, b.Branch)
	if launchID == "" {
		launchID = ack
	}
	return Plan{
		Handle:          h,
		Repo:            r.Mission.Repo,
		Slug:            r.Mission.Slug,
		Mux:             mux,
		Step:            step,
		Session:         armySession,
		CommanderWindow: commanderWindow,
		CaptainWindow:   seatLabel(captainPrefix, r.Mission.Slug),
		Cwd:             b.Cwd,
		Branch:          b.Branch,
		CaptainArgv:     captainArgv(),
		CaptainBrief:    captainPrompt(h, launchID),
		Ack:             ack,
	}, nil
}
