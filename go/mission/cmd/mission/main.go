package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/pisession"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

const help = `mission — work that survives the agent

General:
  mission list [--json]                    Unfinished missions, then finished in the last day
  mission define REPO/SLUG --file brief.md  Edit unmerged steps; merged and running steps are frozen
  mission accept REPO/SLUG [C02] --note TEXT
      Accept checked evidence without rerunning checks; omit the id only when one waits
  mission start REPO/SLUG                 Seat the captain for sortie 1 of a ready mission
  mission stop REPO/SLUG [--note TEXT]    Stop the crew; claims and session ids are kept
  mission resume REPO/SLUG                Restart the stopped captain and runs in the same sortie
  mission reopen REPO/SLUG [--from scratch]
      Next sortie of a failed or canceled mission with fresh attempts; scratch cuts a new branch
  mission cancel REPO/SLUG --note TEXT     Release claims and cancel; succeeded is unchanged
  mission retry STEP --note TEXT          Start a fresh attempt from the recorded step base

Crew:
  mission steps [REPO[/SLUG]] [--state S]   Step board; --record returns the ledger
  mission claim STEP [--agent NAME] [--take]
  mission release STEP [--note TEXT]
  mission complete STEP --brief FILE [--evidence REF]... [--note TEXT] [--cwd DIR]
      Run every declared check; required failures keep the claim; advisory: checks never block
  mission fail STEP --brief FILE [--note TEXT]
  mission open STEP [RUN] [--go]           Focus a run or show its resume command
  mission run STEP [--harness H] [--model M] [--headless] [--fresh] [--take]
      Without --harness the step's labels name the harness and model
  mission run STEP [--agent NAME] -- COMMAND ARGS...
  mission attach REPO/SLUG [STEP] --harness H --session-id ID [--session-file PATH] [--pid PID]
  mission heartbeat [REPO/SLUG]           Beat for $MISSION_RUN
  mission progress REPO/SLUG --status working --summary TEXT --event-id ID
      [--actor TROOPER] [--next TEXT] [--blocker TEXT] [--evidence PATH]
  mission verify [REPO/SLUG]              Run checks for $MISSION_RUN
  mission ask REPO/SLUG --text TEXT [--step S02] [--kind decision]
  mission ask --list REPO/SLUG
A STEP is S01, REPO/SLUG S01, or REPO/SLUG/S01 ($MISSION_HANDLE fills REPO/SLUG).

Setup and launch:
  mission checks                         List registered check presets
  mission repo add dotfiles --checkout ~/dotfiles
  mission workspace REPO/SLUG [--base main] [--root PATH | --cwd EXISTING_WORKTREE]
  mission attach REPO/SLUG --session-id ID --session-file PATH --cwd WORKTREE --workspace ID --pane ID
  mission plan | deploy REPO/SLUG [--mux rex]
  mission launch REPO/SLUG [--ack | --release --launch-id ID]
  mission demo --vault ./demo-vault        Seed isolated, simulated records

` + busHelp + `
` + holotableHelp + `
Global: --vault PATH (default $MISSION_VAULT or ~/vault), --json, --as PROFILE
Data commands print one readable line per result in a terminal and one JSON
envelope (with next_command) otherwise. No command specified: help.
list prints plain lines unless --json is given.
--json guarantees JSON on stdout, even in a terminal, and disables prompts.
Hook context: MISSION_HANDLE, MISSION_RUN, MISSION_VAULT.
The run wrapper supplies these plus MISSION_ARTIFACT, MISSION_BRIEF, MISSION_STEP.
Use --kind implementation for writers; run requires an existing linked worktree.
`

var humanOutput = false

func emit(v any, e error) int { return emitTo(os.Stdout, v, e, humanOutput) }

func emitTo(w io.Writer, v any, e error, human bool) int {
	out := map[string]any{"ok": e == nil}
	code := 0
	if e != nil {
		key := "io_error"
		if d, ok := e.(*mission.DomainError); ok {
			key = d.Code
		}
		out["error"] = map[string]string{"code": key, "message": e.Error()}
		if _, bus := v.(busResponse); v != nil && (key == "checks_failed" || bus) {
			out["data"] = v
		}
		code = 1
		switch key {
		case "usage", "invalid_handle", "not_found", "invalid_mission", "invalid_slug", "unknown_actor":
			code = 2
		case "busy", "claim_held", "claim_unknown", "checkpoint_pending", "review_pending", "step_blocked", "worktree_busy":
			code = 3
		}
	} else {
		out["data"] = v
	}
	if human {
		for _, line := range humanLines(v, e) {
			fmt.Fprintln(w, line)
		}
		return code
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return 1
	}
	return code
}

func main() { os.Exit(execute(os.Args[1:])) }

func execute(argv []string) int {
	if os.Getenv(retryExecEnv) == "1" && len(argv) >= 2 {
		return retryExec(argv)
	}
	a, e := platform.ParseArgs(argv)
	humanOutput = !a.Has("json") && (platform.Terminal() || a.At(0) == "list")
	if err := authorize(a.At(0), a); err != nil {
		if isBusCommand(a.At(0)) {
			return emit(busResponse{"next": "mission help"}, err)
		}
		return emit(nil, err)
	}
	if isBusCommand(a.At(0)) {
		return cmdBus(a, e)
	}
	if a.At(0) == "holotable" || a.At(0) == "holo" {
		// The chat TUI also reads only the bus store, never the vault.
		return cmdHolotable(a, e)
	}
	cmd := a.At(0)
	if cmd == "create" {
		return emit(nil, createRemoved())
	}
	if e != nil {
		return emit(nil, e)
	}
	if cmd == "" || cmd == "help" || a.Has("help") {
		if a.Has("json") {
			return emit(map[string]string{"usage": help, "output": "json", "default_command": "help"}, nil)
		}
		fmt.Print(help)
		return 0
	}
	vault := platform.Fallback(a.Get("vault"), platform.Fallback(os.Getenv("MISSION_VAULT"), "~/vault"))
	if cmd == "demo" && !a.Has("vault") {
		return emit(nil, mission.Problem("usage", "demo requires an explicit --vault pointing to an isolated directory"))
	}
	store, e := vaultfs.Open(vault)
	if e != nil {
		return emit(nil, e)
	}
	s := newApp(store, checks.New(), hostCatalog{}, gitworktree.Workspace{}, writeVerb(cmd, a))
	v, e := dispatch(cmd, a, s)
	return emit(v, e)
}

type hostCatalog struct{ gitworktree.Catalog }

func (hostCatalog) SessionHeader(file string) (mission.SessionHeader, error) {
	return pisession.Header(file)
}

func writeVerb(cmd string, a platform.Args) string {
	for _, group := range []string{"step", "checkpoint", "review", "repo"} {
		if cmd == group && a.At(1) != "" {
			return "mission " + cmd + " " + a.At(1)
		}
	}
	return "mission " + cmd
}

func createRemoved() error {
	return mission.Problem("usage", "create was removed; use mission define REPO/SLUG --file brief.md")
}

func dispatch(cmd string, a platform.Args, s *App) (any, error) {
	if e := authorize(cmd, a); e != nil {
		return nil, e
	}
	switch cmd {
	case "list":
		return s.missionList()
	case "define":
		return cmdDefine(a, s)
	case "accept":
		return cmdAccept(a, s)
	case "repo":
		return cmdRepo(a, s)
	case "checks":
		return cmdChecks(a, s)
	case "steps":
		return cmdBoard(a, s)
	case "create":
		return nil, createRemoved()
	case "reopen":
		return cmdReopen(a, s)
	case "retry":
		return cmdRetry(a, s)
	case "start":
		return cmdStart(a, s)
	case "stop":
		return cmdStop(a, s)
	case "resume":
		return cmdResume(a, s)
	case "captain":
		return cmdCaptain(a, s)
	case "open":
		return cmdOpen(a, s)
	case "cancel":
		return cmdCancel(a, s)
	case "verify":
		return cmdVerify(a, s)
	case "claim":
		return cmdClaim(a, s)
	case "workspace":
		return cmdWorkspace(a, s)
	case "attach":
		return cmdAttach(a, s)
	case "plan":
		return cmdPlan(a, s)
	case "deploy":
		return cmdDeploy(a, s)
	case "launch":
		return cmdLaunch(a, s)
	case "progress":
		return cmdProgress(a, s)
	case "hook":
		return cmdHook(a, s)
	case "fail":
		return cmdFail(a, s)
	case "complete":
		return cmdComplete(a, s)
	case "release":
		return cmdRelease(a, s)
	case "heartbeat":
		return cmdHeartbeat(a, s)
	case "ask":
		return cmdAsk(a, s)
	case "run":
		return cmdRun(a, s)
	case "demo":
		return seedDemo(s)
	}
	return nil, mission.Problem("usage", "unknown command %q; run mission help", cmd)
}
