package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
)

var (
	fencePattern   = regexp.MustCompile("(?s)```[a-z]*\n(.*?)```")
	spanPattern    = regexp.MustCompile("`([^`\n]+)`")
	commandPattern = regexp.MustCompile(`(?:^|[^/\w-])mission (?:--json |--as \S+ |--state-dir \S+ )*([a-z][a-z-]*)`)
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
		if isBusCommand(name) || name == "help" || name == "holotable" || name == "holo" {
			continue
		}
		a, e := parseArgs([]string{name})
		must(t, e)
		if _, e := dispatch(name, a, s); e != nil && strings.Contains(e.Error(), "unknown command") {
			t.Errorf("the skill names `mission %s`, which the CLI does not know", name)
		}
	}
}

func TestEveryFlagTheSkillNamesExists(t *testing.T) {
	skill := readRepoFile(t, skillPath)
	names := codeCommands(skill)
	for _, flag := range docFlags(skill) {
		if !slices.ContainsFunc(names, func(verb string) bool {
			_, err := parseArgs([]string{verb, flag + "=true"})
			return err == nil
		}) {
			t.Errorf("unknown skill flag %s", flag)
		}
	}
	for file, text := range map[string]string{skillPath: skill, "README": readRepoFile(t, "go/mission/README.md"), "--help": help} {
		for _, flag := range []string{"--tracker", "--github-repo", "--linear-team", "--linear-state"} {
			if !slices.Contains(docFlags(text), flag) {
				t.Errorf("%s missing %s", file, flag)
			}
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
	s, h := fixture(t)
	r, e := s.ledger().Load(h)
	must(t, e)
	docs := map[string]string{"generated captain briefing": sortie.CaptainOrders(r)}
	for _, file := range []string{skillPath, profiles + "mission-captain.md", profiles + "mission-commander.md", "go/mission/README.md"} {
		docs[file] = readRepoFile(t, file)
	}
	helpFlags := docFlags(help + "\n" + busHelp)
	for name, doc := range docs {
		for _, line := range docCommandLines(doc) {
			m := commandPattern.FindStringSubmatchIndex(line)
			if m == nil {
				if flags := docFlags(line); len(flags) == 1 && line == flags[0] && !slices.Contains(helpFlags, line) {
					if _, e := parseArgs([]string{line + "=true"}); e != nil {
						t.Errorf("%s: invalid option %s: %v", name, line, e)
					}
				}
				continue
			}
			verb := line[m[2]:m[3]]
			if isBusCommand(verb) {
				continue // Checked by TestBusDocsMatchCLI.
			}
			if verb != "help" && verb != "holo" && !regexp.MustCompile(`(?m)^  mission `+verb+`\b`).MatchString(help) {
				t.Errorf("%s: command %s not in help (%s)", name, verb, line)
			}
			for _, flag := range docFlags(line) {
				if _, e := parseArgs([]string{verb, flag + "=true"}); e != nil {
					t.Errorf("%s: invalid option %s for %s: %v", name, flag, verb, e)
				}
			}
		}
		code := strings.Join(docCommandLines(doc), "\n")
		for _, match := range regexp.MustCompile(`(?:--as[ =]|MISSION_ACTOR=)([a-z][a-z0-9-]+)`).FindAllStringSubmatch(code, -1) {
			if _, e := mission.RoleOf(match[1]); e != nil {
				t.Errorf("%s: invalid acting role: %v", name, e)
			}
		}
	}
	skill := docs[skillPath]
	_, labelRows, ok := strings.Cut(markdownSection(t, skill, "## Harnesses and labels"), "| Definition key |")
	if !ok {
		t.Fatal("skill has no label table")
	}
	var labels []string
	for _, row := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` ").FindAllStringSubmatch(labelRows, -1) {
		labels = append(labels, row[1])
	}
	slices.Sort(labels)
	wantLabels := []string{"agent", "attempts", "captain_harness", "captain_model", "check_every", "harness", "judge_model", "model", "output", "sorties", "update_every"}
	if !slices.Equal(labels, wantLabels) {
		t.Errorf("skill labels %v, want %v", labels, wantLabels)
	}
	ranks := markdownSection(t, skill, "## Ranks")
	rows := regexp.MustCompile("(?m)^\\| `[a-z_]+` \\|").FindAllString(ranks, -1)
	if len(rows) != len(mission.Permissions) {
		t.Errorf("permissions table has %d rows, want %d", len(rows), len(mission.Permissions))
	}
	for _, match := range regexp.MustCompile("`([a-z]+-<slug>(?:-<n>)?)`").FindAllStringSubmatch(ranks, -1) {
		if _, e := mission.RoleOf(strings.NewReplacer("<slug>", "sample", "<n>", "1").Replace(match[1])); e != nil {
			t.Errorf("skill has an invalid profile: %v", e)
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

func TestSkillExplainsTheStatesThatWait(t *testing.T) {
	lines := strings.Split(readRepoFile(t, skillPath), "\n")
	start := slices.Index(lines, "| Status | Meaning |")
	if start < 0 {
		t.Fatal("skill has no status table")
	}
	var rows []string
	for _, line := range lines[start+2:] {
		if !strings.HasPrefix(line, "|") {
			break
		}
		rows = append(rows, line)
	}
	if len(rows) != 4 || !strings.Contains(rows[0], "`parked`") || !strings.Contains(rows[1], "`waiting`") || !strings.Contains(rows[2], "`stopped`") || !strings.Contains(rows[3], "`merging`") {
		t.Fatalf("skill status table = %q", rows)
	}
}

func TestRepoDoesNotCallRemovedMissionCommands(t *testing.T) {
	verbs := strings.Join(removedCommands, "|")
	patterns := []string{
		`(^|[[:space:]$(\x60"'])mission[[:space:]]+((--json|--as[[:space:]]+[^[:space:]]+)[[:space:]]+)*(` + verbs + `)([[:space:]]+(--|\$|[%<{A-Z])|[\x60"']|$)`,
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

func TestCodysAskCommandsAreNamedTheSameEverywhere(t *testing.T) {
	for _, file := range []string{skillPath, "pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md", "go/mission/README.md"} {
		doc := strings.Join(strings.Fields(readRepoFile(t, file)), " ")
		for _, command := range []string{"mission --as commander start REPO/SLUG --source MESSAGE", "mission --as commander delegate --source MESSAGE", "--running"} {
			if !strings.Contains(doc, command) {
				t.Errorf("%s does not name %q", file, command)
			}
		}
		if !regexp.MustCompile(`mission --as commander define REPO/SLUG --file brief\.md --source|--as commander --source MESSAGE`).MatchString(doc) {
			t.Errorf("%s does not say how Cody records the request a mission came from", file)
		}
	}
	if who := mission.Who("start"); who != "general" {
		t.Errorf("start belongs to %s, want the general", who)
	}
}

func TestTheSkillsExampleBriefDefinesAMission(t *testing.T) {
	_, rest, found := strings.Cut(readRepoFile(t, skillPath), "<!-- brief -->\n```yaml\n")
	example, _, closed := strings.Cut(rest, "```")
	if !found || !closed {
		t.Fatal("the skill has no example brief")
	}
	f := newStartFixture(t)
	brief := filepath.Join(t.TempDir(), "brief.md")
	must(t, os.WriteFile(brief, []byte(example), 0o600))
	if _, err := generalCLI(t, f.s, "define", "dotfiles/expired-links", "--file", brief); err != nil {
		t.Fatal(err)
	}
	if got := load(t, f.s, "dotfiles/expired-links").Mission.Steps[0].Checks; !slices.Contains(got, "cmd:go test ./login -run ExpiredLink") {
		t.Fatalf("checks = %q", got)
	}
}

func TestHelpIsForEveryRank(t *testing.T) {
	out := captureStdout(t, func() {
		if code := execute([]string{"start", "--help", "--as", "commander"}); code != 0 {
			t.Errorf("exit %d", code)
		}
	})
	if !strings.Contains(out, "mission start REPO/SLUG") {
		t.Fatalf("no help: %s", out)
	}
}
