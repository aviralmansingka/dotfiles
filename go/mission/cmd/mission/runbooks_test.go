package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	lowerWord    = regexp.MustCompile(`^[a-z][a-z|-]*$`)
	runbookFence = regexp.MustCompile("(?ms)^[ \t]*```[a-z]*\n(.*?)^[ \t]*```")
)

func runbookCommands(doc string) []string {
	var out []string
	for _, block := range runbookFence.FindAllStringSubmatch(doc, -1) {
		joined := strings.ReplaceAll(block[1], "\\\n", " ")
		for line := range strings.Lines(joined) {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, "mission ") {
				out = append(out, line)
			}
		}
	}
	return out
}

func splitShellLine(line string) []string {
	var words []string
	var word strings.Builder
	quote, inWord := rune(0), false
	for _, r := range line + " " {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, word.String())
			}
			word.Reset()
			inWord = false
		case !inWord && strings.ContainsRune("#|;&>", r):
			return words
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	return words
}

func helpUsage(verb, sub string) (usage string, found bool) {
	var entry []string
	flush := func() {
		if len(entry) == 0 {
			return
		}
		for _, form := range strings.Split(strings.TrimPrefix(entry[0], "mission "), " | ") {
			words := strings.Fields(form)
			if len(words) == 0 || words[0] != verb {
				continue
			}
			if len(words) > 1 && lowerWord.MatchString(words[1]) && !slices.Contains(strings.Split(words[1], "|"), sub) {
				continue
			}
			usage, found = usage+strings.Join(entry, "\n")+"\n", true
		}
		entry = nil
	}
	for line := range strings.Lines(help) {
		switch trimmed := strings.TrimSpace(line); {
		case strings.HasPrefix(line, "  mission "):
			flush()
			entry = []string{trimmed}
		case strings.HasPrefix(line, "      ") && entry != nil:
			entry = append(entry, trimmed)
		default:
			flush()
		}
	}
	flush()
	return usage, found
}

func runbookProblem(line string) error {
	a, err := parseArgs(splitShellLine(line)[1:])
	if err != nil {
		return err
	}
	verb, sub := a.At(0), a.At(1)
	usage, found := helpUsage(verb, sub)
	if !found {
		return fmt.Errorf("mission help has no `mission %s` or `mission %s %s`", verb, verb, sub)
	}
	for k := range a.Flags {
		switch {
		case k == "as" || k == "json" || k == "vault" || k == "help":
		case isBusCommand(verb) && !busOptionAllowed(verb, sub, k):
			return fmt.Errorf("%s does not take --%s", busSubcommand(verb, sub), k)
		case !isBusCommand(verb) && !strings.Contains(usage, "--"+k):
			return fmt.Errorf("mission %s does not take --%s", verb, k)
		}
	}
	return nil
}

func TestRunbookCommandsMatchTheCLI(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(repoRoot(t), "docs", "mission-*.md"))
	must(t, err)
	if len(paths) < 3 {
		t.Fatalf("found runbooks %v; want docs/mission-add.md, -adjust.md and -deploy.md", paths)
	}
	for _, path := range paths {
		rel, _ := filepath.Rel(repoRoot(t), path)
		lines := runbookCommands(readRepoFile(t, rel))
		if len(lines) == 0 {
			t.Errorf("%s has no mission commands in code blocks", rel)
		}
		for _, line := range lines {
			if err := runbookProblem(line); err != nil {
				t.Errorf("%s: %q: %v", rel, line, err)
			}
		}
	}
}

func TestRunbookCheckRejectsUnknownCommandsAndFlags(t *testing.T) {
	for _, line := range []string{
		"mission frobnicate REPO/SLUG",
		"mission slack ping",
		"mission start REPO/SLUG --harness pi",
		"mission stop REPO/SLUG --reason later",
		`mission post m/REPO/SLUG "hi" --thread 4`,
		"mission doctor --agnet captain",
	} {
		if runbookProblem(line) == nil {
			t.Errorf("%q passed the runbook check", line)
		}
	}
	for _, line := range []string{
		`mission --as captain-x post m/REPO/SLUG "a # b | c" --label k=v # comment`,
		"mission repo add REPO --checkout ~/REPO --tracker github --github-repo OWNER/REPO",
		"mission inbox mark --through 7",
		"mission github run --once",
	} {
		if err := runbookProblem(line); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
}
