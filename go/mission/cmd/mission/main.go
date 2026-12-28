package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/clock"
)

const help = `mission — work that survives the agent

General:
  mission --version                        Print the build revision and time
  mission list [--json]                    Unfinished missions, then finished in the last day
  mission define REPO/SLUG --file brief.md [--source MESSAGE]...
                                          Edit unmerged steps; merged and running steps are frozen.
                                          The commander names the general's message it came from
  mission propose REPO/SLUG --file brief.md --title TITLE --note WHY [--edit N]
      Ask the general to accept a spec change in the mission's edit thread; --edit revises one
  mission propose REPO/SLUG --output brief.md  Write the current brief to edit
  mission accept REPO/SLUG [C02] --note TEXT
      Accept checked evidence without rerunning checks; omit the id only when one waits
  mission start REPO/SLUG                 Seat the captain for sortie 1 of a ready mission
  mission --as commander start REPO/SLUG --source MESSAGE
      Start a ready mission that was defined from the general's message, or that the message names
  mission park REPO/SLUG --on TARGET --note TEXT
      Park until TARGET is done; TARGET is a mission handle, #N or a GitHub issue or pull request URL
  mission fix REPO/SLUG --text TEXT         Captain only: add a step that fixes what
                                            blocks the mission's open pull request
  mission checked REPO/SLUG --note TEXT     Captain only: record what a timed check
                                            found, without a post
  mission unpark REPO/SLUG --note TEXT      Send a parked mission on by hand
  mission stop REPO/SLUG [--note TEXT]    Stop the crew; claims and session ids are kept
  mission resume REPO/SLUG                Restart the stopped captain and runs in the same sortie
  mission reopen REPO/SLUG [--from scratch]
      Next sortie of a failed or canceled mission with fresh attempts; scratch cuts a new branch
  mission cancel REPO/SLUG --note TEXT     Release claims and cancel; succeeded is unchanged
  mission retry STEP --note TEXT          Start a fresh attempt from the recorded step base
  mission pr REPO/SLUG                    Open or find the pull request again after a push or GitHub failure

Crew:
  mission steps [REPO[/SLUG]] [--state S]   Step board and ticket URL; --record returns the ledger
  mission claim STEP [--agent NAME] [--take]
  mission release STEP [--note TEXT]
  mission complete STEP --brief FILE [--evidence REF]... [--note TEXT] [--cwd DIR]
      Run every declared check; required failures keep the claim; advisory: checks never block
  mission fail STEP --brief FILE [--note TEXT]
  mission open STEP [RUN] [--go]           Focus a run or show its resume command
  mission open --actor NAME               Focus, maximize or revive an agent's Rex pane
  mission revive NAME --cwd DIR [--tagged]
                                          Resume a captain or finished crew member here; --tagged closes it when idle
  mission revive commander --cwd DIR --project NAME
                                          Run the project's commander tab, which mission dispatch opens
  mission run STEP [--harness H] [--model M] [--headless] [--fresh] [--take]
      Without --harness the step's labels name the harness and model
  mission run STEP [--agent NAME] -- COMMAND ARGS...
  mission attach REPO/SLUG [STEP] --harness H --session-id ID [--session-file PATH] [--pid PID]
  mission heartbeat [REPO/SLUG]           Beat for $MISSION_RUN
  mission progress REPO/SLUG --status working --summary TEXT --event-id ID
      [--actor TROOPER] [--next TEXT] [--blocker TEXT] [--evidence PATH]
  mission verify [REPO/SLUG]              Run checks for $MISSION_RUN
  mission ask REPO/SLUG STEP --text TEXT [--option "LABEL; DETAIL"]... [--multi] [--recommend LABEL|N]
      [--to captain|commander|general] [--idempotency-key KEY]
  mission ask --list REPO/SLUG
  mission report ID --text TEXT           As the commander, post a report mission dispatch asked for
  mission delegate --source MESSAGE [--to CLONE]... [--mission REPO/SLUG]... [--pr REF] [--running [--project NAME]] [--text TEXT]
      As the commander, pass the general's message to each clone once
  mission answer DECISION [TEXT] [--pick N]... --source MESSAGE --as commander
      Answer a decision with the general's own words; the first answer counts
  mission --as commander accept|retry|stop|resume|reopen|unpark|cancel REPO/SLUG ... --source MESSAGE
      Carry out the general's word: MESSAGE is theirs, newer than what it decides, and acts once per mission
A STEP is S01, REPO/SLUG S01, or REPO/SLUG/S01 ($MISSION_HANDLE fills REPO/SLUG).

Setup and demo:
  mission checks                         List registered check presets
  mission repo list                       Show checkout bindings and tracker settings
  mission repo add REPO --checkout DIR --tracker none [--remote URL]
  mission repo add REPO --checkout DIR --tracker github --github-repo OWNER/REPO
  mission repo add REPO --checkout DIR --tracker linear --linear-team KEY_OR_UUID
      [--linear-state STATUS=NAME]...    Example: --linear-state 'waiting=In Review'
      [--read-only yes|no]               yes reads tickets and never writes to them
  mission repo machine REPO MACHINE|any  Run its missions and answer its channels on one machine;
      a mission's machine:MACHINE label overrides it
  mission project add NAME --repo REPO [--label KEY:VALUE] | project list | project rm NAME
  mission memory [--project NAME]        List the general's standing rules and decisions for a project
  mission memory add TEXT [--decision] [--project NAME | --everywhere] [--replaces N]
  mission memory rm N | mission memory history
      The commander adds --source MESSAGE, the general's own message to him; other agents only list.
      Notes stay on the bus, never in GitHub or Linear. Cody, captains and troopers start with them.
  mission workspace REPO/SLUG [--base main] [--root PATH | --cwd EXISTING_WORKTREE]
  mission attach REPO/SLUG --session-id ID --session-file PATH --cwd WORKTREE --workspace ID --pane ID
  mission demo --state-dir ./demo         Seed isolated, simulated records
  mission evidence sha256:HEX            Fetch evidence recorded on any host to a local file
  mission tickets [REPO] [--finished]    List every Linear ticket, open ones by default; view only
  mission tracker sync                   Read GitHub and Linear now; mission serve does it every minute
  mission tracker keep REPO/SLUG mission|tracker  Settle a spec conflict with one side's version
  mission migrate [--vault PATH] [--dry-run] [--only REPO/SLUG] [--include-active]
                                         Move the vault ledger at --vault (default ~/vault) onto the bus, once

Mission tickets:
  The bus (MISSION_BUS) is the store. A new repo names its tracker: github, linear or none.
  Omit --tracker to keep an existing repo's settings.
  An open issue or ticket labeled mission is a mission; define is only for making one from a file.
  GitHub uses GITHUB_TOKEN or gh auth token. Linear uses LINEAR_API_KEY.
  Tickets or queued writes prevent a destination change. Each mission has one issue.
  After the bus commits, writes refresh the marked block and labels. Older missions
  get a ticket and one summary per passed step on the next write. Outages queue retries.
  define posts the definition event; start, stop, resume and cancel post state changes.
  claim and run post the agent, machine, harness and model. retry and reopen post a retry.
  complete runs checks first and sends nothing on required failure. complete and fail
  post the result briefing, checks, commit and evidence hashes. fail can quote a log excerpt.
  accept posts the decision, note and evidence hash. Final success or failure adds a comment.
  Other writes refresh without routine comments. Reads and heartbeats do not sync.
  Full check logs, evidence files, worktrees, branches, heartbeats and sessions stay local.

` + busHelp + `
` + holotableHelp + slackHelp + syncHelp + dispatchHelp + usageHelp + serveHelp + importHelp + doctorHelp + `
Global: --state-dir PATH for briefs, artifacts and check logs (default $MISSION_STATE or ~/.local/state/mission),
  --json, --as PROFILE
Data commands print one readable line per result in a terminal and one JSON
envelope (with next_command) otherwise. No command specified: help.
list prints plain lines unless --json is given.
--json guarantees JSON on stdout, even in a terminal, and disables prompts.
Hook context: MISSION_HANDLE, MISSION_RUN, MISSION_STATE.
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

func main() {
	clock.Start(os.Getenv("MISSION_CLOCK"))
	os.Exit(execute(os.Args[1:]))
}

func printUsage(a Args) int {
	if a.Has("json") {
		return emit(map[string]string{"usage": help, "output": "json", "default_command": "help"}, nil)
	}
	fmt.Print(help)
	return 0
}

func execute(argv []string) int {
	if len(argv) == 1 && (argv[0] == "--version" || argv[0] == "version") {
		fmt.Println(versionLine())
		return 0
	}
	if err := remoteUser(); err != nil {
		return emit(nil, err)
	}
	a, e := parseArgs(argv)
	humanOutput = !a.Has("json") && (terminal() || a.At(0) == "list")
	if err := authorize(a.At(0), a); err != nil {
		if a.Has("help") {
			return printUsage(a)
		}
		if isBusCommand(a.At(0)) {
			return emit(busResponse{"next": "mission help"}, err)
		}
		return emit(nil, err)
	}
	if isBusCommand(a.At(0)) {
		return cmdBus(a, e)
	}
	if a.At(0) == "slack" {
		return cmdSlack(a, e)
	}
	if a.At(0) == "github" || a.At(0) == "linear" || a.At(0) == "sync" {
		return cmdSync(a, e)
	}
	if a.At(0) == "dispatch" {
		return cmdDispatch(a, e)
	}
	if a.At(0) == "usage" {
		return cmdUsage(a, e)
	}
	if a.At(0) == "doctor" {
		return cmdDoctor(a, e)
	}
	if a.At(0) == "import" {
		return cmdImport(a, e)
	}
	if a.At(0) == "serve" {
		return cmdServe(a, e)
	}
	if a.At(0) == "holotable" || a.At(0) == "holo" {
		// The chat TUI also reads only the bus store, never the vault.
		return cmdHolotable(a, e)
	}
	cmd := a.At(0)
	if err := removedCommand(cmd); err != nil {
		return emit(nil, err)
	}
	if e != nil {
		return emit(nil, e)
	}
	if cmd == "" || cmd == "help" || a.Has("help") {
		return printUsage(a)
	}
	state := statePath(a)
	if cmd == "demo" && !a.Has("state-dir") {
		return emit(nil, mission.Problem("usage", "demo requires an explicit --state-dir pointing to an isolated directory"))
	}
	s, e := loadApp(state, writeVerb(cmd, a))
	if e != nil {
		return emit(nil, e)
	}
	if cmd == "list" || cmd == "steps" || cmd == "start" {
		s.freshen()
	}
	v, e := dispatch(cmd, a, s)
	return emit(v, e)
}

func writeVerb(cmd string, a Args) string {
	for _, group := range []string{"step", "checkpoint", "review", "repo", "project", "memory"} {
		if cmd == group && a.At(1) != "" {
			return "mission " + cmd + " " + a.At(1)
		}
	}
	return "mission " + cmd
}

func removedCommand(cmd string) error {
	switch cmd {
	case "create":
		return mission.Problem("usage", "create was removed; use mission define REPO/SLUG --file brief.md")
	case "plan", "deploy", "launch":
		return mission.Problem("usage", "%s was removed; use mission start REPO/SLUG", cmd)
	}
	return nil
}

func dispatch(cmd string, a Args, s *app) (any, error) {
	if e := authorize(cmd, a); e != nil {
		return nil, e
	}
	if _, ok := delegatedAction(cmd, a); ok {
		return cmdSteer(cmd, a, s)
	}
	switch cmd {
	case "answer":
		return cmdAnswer(a, s)
	case "list":
		return s.views().Missions()
	case "define":
		return cmdDefine(a, s)
	case "propose":
		return cmdPropose(a, s)
	case "pr":
		return cmdPullRequest(a, s)
	case "accept":
		return cmdAccept(a, s)
	case "repo":
		return cmdRepo(a, s)
	case "project":
		return cmdProject(a, s)
	case "migrate":
		return cmdMigrate(a, s)
	case "tickets":
		return cmdTickets(a, s)
	case "tracker":
		return cmdTracker(a, s)
	case "evidence":
		return cmdEvidence(a, s)
	case "checks":
		return cmdChecks(a, s)
	case "steps":
		return cmdBoard(a, s)
	case "reopen":
		return cmdReopen(a, s)
	case "retry":
		return cmdRetry(a, s)
	case "start":
		return cmdStart(a, s)
	case "stop":
		return cmdStop(a, s)
	case "park":
		return cmdPark(a, s)
	case "fix":
		return cmdFix(a, s)
	case "checked":
		return cmdChecked(a, s)
	case "unpark":
		return cmdUnpark(a, s)
	case "resume":
		return cmdResume(a, s)
	case "captain":
		return cmdCaptain(a, s)
	case "open":
		return cmdOpen(a, s)
	case "revive":
		return cmdRevive(a, s)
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
	case "memory":
		return cmdMemory(a, s)
	case "delegate":
		return cmdDelegate(a, s)
	case "report":
		return cmdReport(a, s)
	case "run":
		return cmdRun(a, s)
	case "demo":
		return s.seeder().Seed()
	}
	if e := removedCommand(cmd); e != nil {
		return nil, e
	}
	return nil, mission.Problem("usage", "unknown command %q; run mission help", cmd)
}
