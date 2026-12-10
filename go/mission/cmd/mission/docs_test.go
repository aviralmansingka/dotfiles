package main

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/platform"
)

var (
	fencePattern   = regexp.MustCompile("(?s)```[a-z]*\n(.*?)```")
	spanPattern    = regexp.MustCompile("`([^`\n]+)`")
	commandPattern = regexp.MustCompile(`(?:^|[^/\w-])mission (?:--json |--as \S+ |--vault \S+ )*([a-z][a-z-]*)`)
)

var (
	ownerFlagPattern = regexp.MustCompile(`--owner\b`)
	removedCommands  = []string{"finish", "new", "step", "record", "pickup", "abandon", "repair", "checkpoint", "close", "next", "ready", "show", "settle", "create", "review", "ui", "render"}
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
	for _, want := range []string{"list", "steps", "define", "run", "complete", "retry", "accept", "open", "attach", "cancel", "post", "wait"} {
		if !slices.Contains(names, want) {
			t.Fatalf("the skill should name mission %s; it names %v", want, names)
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

func TestHelpListsTheBoardCommands(t *testing.T) {
	for _, c := range []string{"list", "steps", "define", "run", "claim", "release", "complete", "fail", "reopen", "retry", "cancel", "accept", "open"} {
		if !strings.Contains(help, "\n  mission "+c+" ") {
			t.Errorf("help does not list mission %s", c)
		}
	}
	for _, gone := range []string{"settle", "--owner [", "repair REPO", "quiet", "mission create", "mission review", "mission ui", "mission render", "--reset"} {
		if strings.Contains(help, gone) {
			t.Errorf("help still documents %q", gone)
		}
	}
}
