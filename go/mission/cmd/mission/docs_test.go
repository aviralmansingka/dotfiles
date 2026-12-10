package main

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

var (
	fencePattern   = regexp.MustCompile("(?s)```[a-z]*\n(.*?)```")
	spanPattern    = regexp.MustCompile("`([^`\n]+)`")
	commandPattern = regexp.MustCompile(`(?:^|[^/\w-])mission (?:--json |--as \S+ |--vault \S+ )*([a-z][a-z-]*)`)
)

var (
	ownerFlagPattern = regexp.MustCompile(`--owner\b`)
	removedCommands  = []string{"finish", "new", "step", "record", "pickup", "abandon", "repair", "checkpoint", "close", "next", "ready", "show", "settle", "create", "review", "ui", "render", "plan", "deploy", "launch"}
)

func skillCommands(t *testing.T) []string {
	t.Helper()
	return codeCommands(readRepoFile(t, skillPath))
}

func codeCommands(doc string) []string {
	code := []string{}
	for _, m := range fencePattern.FindAllStringSubmatch(doc, -1) {
		code = append(code, m[1])
	}
	for _, m := range spanPattern.FindAllStringSubmatch(fencePattern.ReplaceAllString(doc, ""), -1) {
		code = append(code, m[1])
	}
	out := []string{}
	for _, m := range commandPattern.FindAllStringSubmatch(strings.Join(code, "\n"), -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

func TestEveryCommandTheSkillNamesExists(t *testing.T) {
	s, _ := fixture(t)
	names := skillCommands(t)
	for _, want := range []string{"list", "define", "start", "stop", "resume", "reopen", "accept", "cancel", "steps", "run", "claim", "complete", "fail", "retry", "progress", "heartbeat", "open", "attach", "post", "wait"} {
		if !slices.Contains(names, want) {
			t.Errorf("the skill should name mission %s; it names %v", want, names)
		}
	}
	for _, name := range names {
		if isBusCommand(name) || name == "help" {
			continue
		}
		a, e := platform.ParseArgs([]string{name})
		must(t, e)
		if _, e := dispatch(name, a, s); e != nil && strings.Contains(e.Error(), "unknown command") {
			t.Errorf("the skill names `mission %s`, which the CLI does not know", name)
		}
	}
}

func TestNoDocMentionsRemovedCommands(t *testing.T) {
	root := repoRoot(t)
	files := []string{skillPath, "go/mission/README.md"}
	for _, pattern := range []string{"docs/*.md", "pi/.pi/agent/extensions/interactive-subagents/agents/*.md"} {
		matches, e := filepath.Glob(filepath.Join(root, pattern))
		must(t, e)
		for _, m := range matches {
			rel, _ := filepath.Rel(root, m)
			files = append(files, rel)
		}
	}
	for _, f := range files {
		lines := strings.Split(readRepoFile(t, f), "\n")
		for i, line := range lines {
			if strings.Contains(line, "MISSION_TOKEN") || ownerFlagPattern.MatchString(line) {
				t.Errorf("%s:%d names a removed credential flag: %s", f, i+1, line)
			}
		}
		for _, name := range codeCommands(strings.Join(lines, "\n")) {
			if slices.Contains(removedCommands, name) {
				t.Errorf("%s names the removed `mission %s`", f, name)
			}
		}
	}
}

func TestLifecycleDocsMatchCLI(t *testing.T) {
	const profiles = "pi/.pi/agent/extensions/interactive-subagents/agents/"
	for _, file := range []string{skillPath, profiles + "mission-captain.md", profiles + "mission-commander.md", "go/mission/README.md"} {
		doc := readRepoFile(t, file)
		for _, line := range docCommandLines(doc) {
			line = strings.TrimSpace(strings.SplitN(line, "|", 2)[0])
			m := commandPattern.FindStringSubmatchIndex(line)
			if m == nil {
				continue
			}
			verb := line[m[2]:m[3]]
			if isBusCommand(verb) {
				continue // Checked by TestBusDocsMatchCLI.
			}
			if verb != "help" && verb != "holo" && !regexp.MustCompile(`(?m)^  mission `+verb+`\b`).MatchString(help) {
				t.Errorf("%s: command %s not in help (%s)", file, verb, line)
			}
			if _, e := platform.ParseArgs(append([]string{verb}, strings.Fields(line[m[3]:])...)); e != nil && strings.Contains(e.Error(), "unknown option") {
				t.Errorf("%s: %v (%s)", file, e, line)
			}
		}
	}
	skill := readRepoFile(t, skillPath)
	for _, label := range []string{"harness", "model", "attempts", "sorties", "update_every", "captain_harness", "captain_model", "agent", "output"} {
		if !strings.Contains(skill, "| `"+label+"` |") {
			t.Errorf("skill does not explain %s", label)
		}
	}
	for action, roles := range mission.Permissions {
		var names []string
		for _, role := range roles {
			names = append(names, string(role))
		}
		want := "| `" + string(action) + "` | " + strings.Join(names, ", ") + " |"
		if !strings.Contains(skill, want) {
			t.Errorf("skill permissions missing %s", want)
		}
	}
}

func TestRepoDoesNotCallRemovedMissionCommands(t *testing.T) {
	verbs := strings.Join(removedCommands, "|")
	patterns := []string{
		`(^|[[:space:]$(\x60"'])mission[[:space:]]+((--json|--as[[:space:]]+[^[:space:]]+)[[:space:]]+)*(plan|deploy|launch)([[:space:]]+(--|\$|[%<{A-Z])|[\x60"']|$)`,
		`(^|[[:space:]$(\x60"'])mission[[:space:]]+(ready|show|ui|create|review)([[:space:]]+(--|\$|[%<{A-Z])|[\x60"']|$)`,
		`[\x60"']mission[\x60"'][[:space:]]*,[[:space:]]*[\x60"'](` + verbs + `)[\x60"']`,
		`(this\.call|missionCLI|callMission)\(\[["'](` + verbs + `)["']`,
		`--launch-id`,
	}
	args := []string{"grep", "-nE"}
	for _, pattern := range patterns {
		args = append(args, "-e", strings.ReplaceAll(pattern, `\x60`, "`"))
	}
	args = append(args, "--", "rex/", "pi/", "agents/", "go/", "scripts/", ":!*_test.go", ":!*.test.mjs", ":!*.test.ts")
	cmd := exec.Command("git", args...)
	cmd.Dir = repoRoot(t)
	out, e := cmd.CombinedOutput()
	if exit, ok := e.(*exec.ExitError); ok && exit.ExitCode() == 1 {
		return
	}
	if e != nil {
		t.Fatalf("git grep: %v: %s", e, out)
	}
	t.Errorf("stale mission callers:\n%s", out)
}

func TestHelpListsTheBoardCommands(t *testing.T) {
	for _, c := range []string{"list", "steps", "define", "run", "claim", "release", "complete", "fail", "reopen", "retry", "cancel", "accept", "open"} {
		if !strings.Contains(help, "\n  mission "+c+" ") {
			t.Errorf("help does not list mission %s", c)
		}
	}
	for _, gone := range []string{"settle", "--owner [", "repair REPO", "quiet", "mission create", "mission review", "mission ui", "mission render", "--reset", "mission plan", "mission deploy", "mission launch", "--launch-id", "--ack", "--mux"} {
		if strings.Contains(help, gone) {
			t.Errorf("help still documents %q", gone)
		}
	}
}
