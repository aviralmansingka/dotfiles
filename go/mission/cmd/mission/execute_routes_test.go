package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/domain/mission"
)

type cliEnvelope struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Data json.RawMessage `json:"data"`
}

func runCLI(t *testing.T, argv ...string) cliEnvelope {
	t.Helper()
	out := captureStdout(t, func() { execute(argv) })
	var env cliEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("mission %v: %v\n%s", argv, err, out)
	}
	return env
}

func cliVault(t *testing.T) (string, string) {
	t.Helper()
	vault := t.TempDir()
	s, e := openApp(t, vault)
	must(t, e)
	_, e = s.Store.AddRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	r, e := s.ledger().Create(mission.Mission{Repo: "dotfiles", Slug: "cli-ask", Title: "CLI ask", Goal: "Route asks", Kind: "research", Steps: []mission.Step{{Title: "Inspect", Output: "result.md"}}})
	must(t, e)
	return vault, r.Handle
}

func TestExecuteRoutesAskAndList(t *testing.T) {
	vault, h := cliVault(t)
	s, err := openApp(t, vault)
	must(t, err)
	claimTest(t, s, h)
	put := runCLI(t, "--json", "ask", h, "--text", "Which branch?", "--step", "S01", "--kind", "question", "--state-dir", vault, "--as", "captain-test")
	if !put.OK {
		t.Fatalf("mission ask: %+v", put.Error)
	}
	got := runCLI(t, "--json", "ask", "--list", h, "--state-dir", vault)
	if !got.OK {
		t.Fatalf("mission ask --list: %+v", got.Error)
	}
	var listing review.AskListing
	must(t, json.Unmarshal(got.Data, &listing))
	if listing.Handle != h || len(listing.Pending) != 1 || !strings.HasSuffix(listing.Pending[0].Text, "Which branch?") || listing.Pending[0].Labels["kind"] != "decision" {
		t.Fatalf("mission ask --list = %s", got.Data)
	}
}

func TestExecuteRoutesEveryHelpCommand(t *testing.T) {
	vault, _ := cliVault(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MISSION_TOKEN", "")
	t.Setenv("MISSION_ATTEMPT", "")
	ownStdout := map[string]bool{"help": true}
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s+mission ([a-z]+(?:\|[a-z]+)*)`).FindAllStringSubmatch(help, -1) {
		for _, cmd := range strings.Split(m[1], "|") {
			if seen[cmd] || ownStdout[cmd] || isBusCommand(cmd) {
				continue
			}
			seen[cmd] = true
			env := runCLI(t, "--json", cmd, "--state-dir", vault)
			if strings.Contains(env.Error.Message, "unknown command") {
				t.Errorf("help documents mission %s but execute does not route it: %s", cmd, env.Error.Message)
			}
		}
	}
	if !seen["ask"] {
		t.Errorf("help no longer documents mission ask; swept %v", seen)
	}
}
