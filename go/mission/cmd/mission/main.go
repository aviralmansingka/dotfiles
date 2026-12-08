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

A STEP is S01, or REPO/SLUG S01, or REPO/SLUG/S01 ($MISSION_HANDLE fills REPO/SLUG).

  mission steps [REPO[/SLUG]] [--state ready|running|failed|passed|live|stale|unknown]
      Every step with its state, claim (live, stale for how long, unknown,
      released), holder, harness, last checks, and next_command
  mission create REPO/SLUG --file brief.md [--reset]
      Make the mission, or edit its steps, checks, and checkpoints. A step that
      already ran changes only with --reset; a hand edit to mission.md is refused
  mission claim STEP [--agent NAME] [--take]
      A claim never expires: live while its run heartbeats (or its pid lives on
      this host), stale once the beats stop, unknown when it never beat,
      released after complete, fail, or release. A live claim is refused
      naming its holder; a stale one is taken over and recorded on the old
      run; an unknown one needs --take. A run that lost its claim gets
      claim_lost and must stop
  mission release STEP [--note TEXT]
  mission complete STEP [--evidence REF]... [--note TEXT] [--cwd DIR]
      Run the step's declared checks; complete only if every required one
      passes. A failure is logged on the run and the claim is kept. Without a
      claim this is the owner's direct path. A check written advisory:<check>
      records its verdict but never blocks; a missing cmd: tool is inconclusive
  mission fail STEP --note TEXT
  mission reopen STEP                      A failed step becomes ready again
  mission review STEP accept|revise --note TEXT
      Decide the checkpoint after STEP. The decision is bound to the evidence
      hash; changed evidence reopens the review for a fresh look
  mission cancel REPO/SLUG --note TEXT     Release any claim and retire the mission
  mission open STEP [RUN] [--go]
      Focus the run's live rex block; else open a rex window in its cwd titled
      <slug> <step> <actor> showing the resume command (--go runs it); a run
      that cannot resume opens its transcript; a run on another machine prints
      the command to run there. Never claims
  mission run STEP --harness claude|codex|pi|agy [--headless] [--fresh] [--take]
      Claim the step, write brief.md, and start the harness with the briefing
      as its first message: in a new rex window in the worktree when run inside
      rex, else here. The run heartbeats while the harness lives and releases
      the claim when it exits without completing. A step whose last run used
      the same harness resumes that session; --fresh or another harness starts
      over with a Previous runs section in the briefing
  mission run STEP [--agent NAME] -- COMMAND ARGS...
      Any command, which reads $MISSION_BRIEF; completes on a clean exit
  mission attach REPO/SLUG [STEP] --harness H --session-id ID
      [--session-file PATH] [--pid PID]   Register a session started outside
      run (or name the session of $MISSION_RUN); inside rex the seat is read
      from the environment
  mission heartbeat [REPO/SLUG]            Beat for $MISSION_RUN
  mission progress REPO/SLUG --status working --summary TEXT --event-id ID
      [--actor TROOPER] [--next TEXT] [--blocker TEXT] [--evidence PATH]
  mission verify [REPO/SLUG]               Run checks for $MISSION_RUN
  mission checks                           List registered check presets
  mission repo add dotfiles --checkout ~/dotfiles
  mission workspace REPO/SLUG [--base main] [--root PATH | --cwd EXISTING_WORKTREE]
  mission attach REPO/SLUG --session-id ID --session-file PATH --cwd WORKTREE
      --workspace ID --pane ID             The Pi extension's attach
  mission ask REPO/SLUG --text TEXT [--step S02] [--kind decision]
  mission ask --list REPO/SLUG
  mission plan | deploy REPO/SLUG [--mux rex]
  mission launch REPO/SLUG [--ack | --release --launch-id ID]
  mission ui                               Optional human mission desk
  mission render --view overview|attempts|activity|steps [--handle REPO/SLUG]
  mission demo --vault ./demo-vault        Seed isolated, simulated records

Old names keep working for one release and print their replacement on stderr:
  new, step edit → create; list, show, next, step show → steps;
  record, finish → complete; pickup → claim; abandon → release;
  retry → reopen; checkpoint, review reopen → review; close → cancel;
  repair → create. --owner and MISSION_TOKEN are accepted and ignored.

` + busHelp + `
Global: --vault PATH (default $MISSION_VAULT or ~/vault), --json, --as PROFILE
Data commands print one readable line per result in a terminal and one JSON
envelope (with next_command) otherwise. No command specified: list missions.
--json guarantees JSON on stdout, even in a terminal, and disables prompts.
With --json, ui/render return the underlying mission records (use --handle
to select one). Human terminal rendering requires ui/render without --json.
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
		// Bus errors also carry a continuation in data.next.
		if _, bus := v.(busResponse); v != nil && (key == "checks_failed" || bus) {
			out["data"] = v
		}
		code = 1
		switch key {
		case "usage", "invalid_handle", "not_found", "invalid_mission", "invalid_slug":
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
	a, e := platform.ParseArgs(argv)
	if isBusCommand(a.At(0)) {
		// Chat uses its own SQLite store and never opens the mission vault.
		return cmdBus(a, e)
	}
	if e != nil {
		return emit(nil, e)
	}
	cmd := a.At(0)
	if cmd == "help" || a.Has("help") {
		if a.Has("json") {
			return emit(map[string]string{"usage": help, "output": "json", "default_command": "list"}, nil)
		}
		fmt.Print(help)
		return 0
	}
	humanOutput = !a.Has("json") && platform.Terminal()
	aliasNote(cmd, a)
	// Agents get a useful read-only response by default. Charm is explicitly opt-in.
	if cmd == "" {
		cmd = "list"
	}
	if a.Has("json") && (cmd == "ui" || cmd == "render") {
		if a.Has("handle") {
			a.Pos = []string{"show", a.Get("handle")}
			cmd = "show"
		} else {
			cmd = "list"
		}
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
	// ui and render own their stdout, so they return an exit code directly.
	switch cmd {
	case "ui":
		return cmdUI(a, s)
	case "render":
		return cmdRender(a, s)
	}
	v, e := dispatch(cmd, a, s)
	return emit(v, e)
}

// hostCatalog is this machine's mission catalog: gitworktree answers the Git and
// host facts, and pisession reads the Pi session header. The core takes the one
// port, so a test can answer for a second host without a Git or a session file.
type hostCatalog struct{ gitworktree.Catalog }

// SessionHeader reads the identity Pi wrote into a session file.
func (hostCatalog) SessionHeader(file string) (mission.SessionHeader, error) {
	return pisession.Header(file)
}

// writeVerb names one command and, for a group command, its subcommand. It is
// the writer the revision journal records for every save that command makes.
func writeVerb(cmd string, a platform.Args) string {
	for _, group := range []string{"step", "checkpoint", "review", "repo"} {
		if cmd == group && a.At(1) != "" {
			return "mission " + cmd + " " + a.At(1)
		}
	}
	return "mission " + cmd
}

// dispatch maps one CLI command to its handler. Groups live in cmd_*.go.
func dispatch(cmd string, a platform.Args, s *App) (any, error) {
	switch cmd {
	case "repo":
		return cmdRepo(a, s)
	case "new":
		return cmdNew(a, s)
	case "list":
		return s.listViews()
	case "show":
		return cmdShow(a, s)
	case "checks":
		return cmdChecks(a, s)
	case "steps":
		return cmdBoard(a, s)
	case "create":
		return cmdCreate(a, s)
	case "reopen":
		return cmdReopen(a, s)
	case "open":
		return cmdOpen(a, s)
	case "cancel":
		return cmdCancel(a, s)
	case "step":
		return cmdStep(a, s)
	case "verify":
		return cmdVerify(a, s)
	case "next", "ready":
		return s.ready(a.Get("repo"))
	case "claim":
		return cmdClaim(a, s)
	case "pickup":
		return cmdPickup(a, s)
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
	case "settle":
		return cmdSettle(a, s)
	case "hook":
		return cmdHook(a, s)
	case "finish", "fail":
		return cmdFinish(cmd, a, s)
	case "complete":
		return cmdComplete(a, s)
	case "release":
		return cmdRelease(a, s)
	case "heartbeat":
		return cmdHeartbeat(a, s)
	case "ask":
		return cmdAsk(a, s)
	case "checkpoint":
		return cmdCheckpoint(a, s)
	case "review":
		return cmdReviewStep(a, s)
	case "close":
		return cmdClose(a, s)
	case "retry":
		return cmdRetry(a, s)
	case "repair":
		return cmdRepair(a, s)
	case "abandon":
		return cmdAbandon(a, s)
	case "run":
		return cmdRun(a, s)
	case "record":
		return cmdRecord(a, s)
	case "demo":
		return seedDemo(s)
	}
	return nil, mission.Problem("usage", "unknown command %q; run mission help", cmd)
}
