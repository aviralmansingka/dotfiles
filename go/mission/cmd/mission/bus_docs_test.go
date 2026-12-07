package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

// repoRoot is the dotfiles checkout that holds this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const skillPath = "agents/.agents/skills/missions/SKILL.md"

// commsLoop returns the fenced sh block that follows the skill's
// <!-- comms-loop --> marker.
func commsLoop(t *testing.T) string {
	t.Helper()
	lines := strings.Split(readRepoFile(t, skillPath), "\n")
	i := slices.Index(lines, "<!-- comms-loop -->")
	if i < 0 || i+1 >= len(lines) || lines[i+1] != "```sh" {
		t.Fatalf("%s: no <!-- comms-loop --> marker followed by a ```sh fence", skillPath)
	}
	end := slices.Index(lines[i+2:], "```")
	if end < 0 {
		t.Fatalf("%s: the comms-loop fence is not closed", skillPath)
	}
	return strings.Join(lines[i+2:i+2+end], "\n") + "\n"
}

// markdownSection returns the text from a heading line to the next heading of
// the same or a higher level.
func markdownSection(t *testing.T, doc, heading string) string {
	t.Helper()
	start := strings.Index(doc, "\n"+heading+"\n")
	if start < 0 {
		t.Fatalf("no %q section", heading)
	}
	rest := doc[start+1+len(heading):]
	level := strings.Repeat("#", strings.Count(strings.Fields(heading)[0], "#"))
	if end := regexp.MustCompile(`\n#{1,` + fmt.Sprint(len(level)) + `} `).FindStringIndex(rest); end != nil {
		rest = rest[:end[0]]
	}
	return rest
}

// The skill's example names these; the test plays the judge it addresses.
const (
	loopUser     = "ana"
	loopChannel  = "m/dotfiles/session-progress"
	loopWorker   = loopUser + "/worker"
	loopJudge    = loopUser + "/judge"
	judgeAsk     = "Please name the wait timeout in the README."
	judgeVerdict = "Verdict: pass."
)

// TestSkillCommsLoopRuns runs the skill's Comms example verbatim in bash with
// this CLI first on PATH as `mission` and a temporary MISSION_BUS. A judge
// answers the worker's post from this process. Every mission invocation must
// exit 0, so an option or command the CLI does not accept fails the test. A
// second run proves that the idempotency keys make the retry post nothing new.
func TestSkillCommsLoopRuns(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not on PATH")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not on PATH; the skill example uses it")
	}
	script := commsLoop(t)
	dir := t.TempDir()
	busPath := filepath.Join(dir, "bus.db")
	newBus(t)
	t.Setenv("MISSION_BUS", busPath)

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binDir, logPath := filepath.Join(dir, "bin"), filepath.Join(dir, "calls.log")
	must(t, os.MkdirAll(binDir, 0o700))
	wrapper := fmt.Sprintf(`#!/bin/sh
%s=1 '%s' "$@"
code=$?
printf '%%s\t%%s\n' "$code" "$*" >>'%s'
exit "$code"
`, cliMode, exe, logPath)
	must(t, os.WriteFile(filepath.Join(binDir, "mission"), []byte(wrapper), 0o700))

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := sqlitebus.Open(ctx, busPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The judge has posted before, so the worker's @judge resolves.
	if _, err := s.Post(ctx, bus.PostInput{Channel: loopChannel, Author: loopJudge, Text: "Review queue is open."}); err != nil {
		t.Fatal(err)
	}
	judged := make(chan error, 1)
	go func() { judged <- judge(ctx, s) }()

	env := []string{
		"USER=" + loopUser,
		"HOME=" + filepath.Join(dir, "home"),
		"MISSION_BUS=" + busPath,
		"MISSION_VAULT=" + filepath.Join(dir, "vault"),
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	run := func() string {
		cmd := exec.CommandContext(ctx, "bash", "-euo", "pipefail", "-c", script)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			calls, _ := os.ReadFile(logPath)
			t.Fatalf("comms loop: %v\nmission calls (exit, argv):\n%s\nstderr:\n%s\nstdout:\n%s", err, calls, stderr.String(), stdout.String())
		}
		return stdout.String()
	}

	out := run()
	checkLoopCalls(t, logPath)
	if err := <-judged; err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{loopJudge + ": " + judgeAsk, loopJudge + ": " + judgeVerdict} {
		if !strings.Contains(out, want+"\n") {
			t.Fatalf("loop output lacks %q:\n%s", want, out)
		}
	}
	before, err := s.Read(ctx, bus.ReadFilter{})
	if err != nil {
		t.Fatal(err)
	}
	checkLoopStore(ctx, t, s, before)

	// A rerun repeats each post with its key: nothing new is stored.
	run()
	after, err := s.Read(ctx, bus.ReadFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("rerun stored %d new messages; idempotency keys should prevent that", len(after)-len(before))
	}
	checkLoopCalls(t, logPath)
}

// checkLoopCalls fails on each logged mission call that did not exit 0, so an
// option or command the CLI refuses names itself, and checks that the loop ran
// every verb it documents.
func checkLoopCalls(t *testing.T, logPath string) {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	verbs := map[string]bool{}
	for line := range strings.Lines(string(raw)) {
		code, args, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if code != "0" {
			t.Errorf("mission %s exited %s", args, code)
		}
		verbs[strings.Fields(args)[0]] = true
	}
	for _, v := range []string{"whoami", "read", "post", "wait", "reply", "inbox"} {
		if !verbs[v] {
			t.Errorf("the comms loop never ran mission %s; log:\n%s", v, raw)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

// judge waits for the worker's root post, then replies twice in its thread:
// one question and one verdict.
func judge(ctx context.Context, s bus.Store) error {
	var head int64
	for {
		messages, err := s.Read(ctx, bus.ReadFilter{Channel: loopChannel, Author: loopWorker})
		if err != nil {
			return err
		}
		for _, m := range messages {
			if m.Re != 0 {
				continue
			}
			for _, r := range []bus.PostInput{
				{Re: m.ID, Author: loopJudge, Text: judgeAsk},
				{Re: m.ID, Author: loopJudge, Text: judgeVerdict, Labels: map[string]string{"verdict": "pass"}},
			} {
				if _, err := s.Post(ctx, r); err != nil {
					return err
				}
			}
			return nil
		}
		if head, err = s.Wait(ctx, head); err != nil {
			return fmt.Errorf("the worker never posted its review request: %w", err)
		}
	}
}

// checkLoopStore checks what one run of the loop left in the store.
func checkLoopStore(ctx context.Context, t *testing.T, s bus.Store, all []bus.Message) {
	t.Helper()
	var root, thanks *bus.Message
	for i, m := range all {
		if m.Author != loopWorker {
			continue
		}
		if m.Re == 0 {
			root = &all[i]
		} else {
			thanks = &all[i]
		}
	}
	if root == nil || thanks == nil {
		t.Fatalf("want a worker post and a worker reply, got %+v", all)
	}
	if !slices.Equal(root.Mentions, []string{loopJudge}) || root.Labels["step"] != "S02" || root.IdempotencyKey == "" {
		t.Fatalf("worker post = %+v", *root)
	}
	if thanks.Re != root.ID || thanks.ReplyTo == 0 || thanks.IdempotencyKey == "" {
		t.Fatalf("worker reply = %+v", *thanks)
	}
	judgeInbox, err := s.Inbox(ctx, bus.InboxQuery{Actor: loopJudge, Reason: bus.ReasonMention})
	if err != nil || len(judgeInbox) != 1 || judgeInbox[0].Message.ID != root.ID {
		t.Fatalf("judge mention inbox = %+v, %v", judgeInbox, err)
	}
	inbox, err := s.Inbox(ctx, bus.InboxQuery{Actor: loopWorker})
	if err != nil || len(inbox) != 2 {
		t.Fatalf("worker inbox = %+v, %v; want the two judge replies", inbox, err)
	}
	unread, err := s.Inbox(ctx, bus.InboxQuery{Actor: loopWorker, UnreadOnly: true})
	if err != nil || len(unread) != 0 {
		t.Fatalf("worker unread inbox = %+v, %v; inbox mark --through should clear it", unread, err)
	}
}

var (
	docFlagRe    = regexp.MustCompile(`(?:^|[^A-Za-z0-9-])(--[a-z][a-z-]*[a-z])`)
	docCommandRe = regexp.MustCompile("(?m)(?:^|`)mission (?:--as \\S+ )?([a-z]+)")
)

func docFlags(text string) []string {
	var flags []string
	for _, m := range docFlagRe.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(flags, m[1]) {
			flags = append(flags, m[1])
		}
	}
	slices.Sort(flags)
	return flags
}

// TestBusDocsMatchCLI keeps the bus help, docs/mission-bus.md, the README's
// Chat bus section, and the skill's Comms section on one set of commands and
// options. The docs page and README name every bus option the help names and
// no other; the skill names only options the help names. Each names only bus
// commands, and the docs page and README name every command form.
func TestBusDocsMatchCLI(t *testing.T) {
	helpFlags := docFlags(busHelp)
	docs := map[string]string{
		"docs/mission-bus.md":             readRepoFile(t, "docs/mission-bus.md"),
		"go/mission/README.md § Chat bus": markdownSection(t, readRepoFile(t, "go/mission/README.md"), "## Chat bus"),
		skillPath + " § Comms":            markdownSection(t, readRepoFile(t, skillPath), "## Comms"),
	}
	forms := []string{"whoami", "actors", "channels", "channels create", "post", "reply", "read", "tail",
		"wait", "inbox", "inbox mark", "inbox mark --through", "inbox follow", "inbox unfollow", "inbox follows"}
	for name, text := range docs {
		flags := docFlags(text)
		for _, f := range flags {
			if !slices.Contains(helpFlags, f) {
				t.Errorf("%s names %s, which the bus help does not", name, f)
			}
		}
		for _, m := range docCommandRe.FindAllStringSubmatch(text, -1) {
			if !isBusCommand(m[1]) && m[1] != "help" {
				t.Errorf("%s names `mission %s`, which is not a bus command", name, m[1])
			}
		}
		if strings.HasSuffix(name, "§ Comms") {
			continue
		}
		for _, f := range helpFlags {
			if !slices.Contains(flags, f) {
				t.Errorf("%s does not document %s", name, f)
			}
		}
		for _, form := range forms {
			if !strings.Contains(text, form) {
				t.Errorf("%s does not document %q", name, form)
			}
		}
	}
	// Each verb that the CLI routes to the bus is in the help.
	for _, verb := range []string{"whoami", "actors", "channels", "post", "reply", "read", "tail", "wait", "inbox"} {
		if !isBusCommand(verb) || !strings.Contains(busHelp, "mission "+verb) && !strings.Contains(busHelp, "| "+verb) {
			t.Errorf("bus help or router lacks %s", verb)
		}
	}
}
