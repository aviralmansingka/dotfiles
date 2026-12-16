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

const (
	loopUser     = "ana"
	loopChannel  = "m/dotfiles/session-progress"
	loopWorker   = loopUser + "/trooper-demo-1"
	loopJudge    = loopUser + "/judge-demo-1"
	judgeAsk     = "Please name the wait timeout in the README."
	judgeVerdict = "Verdict: pass."
	alertChannel = "ops/alerts"
	alertText    = "@trooper-demo-1 urgent: the deploy is down."
	loopTimeout  = "--timeout 10m"
)

type commsHarness struct {
	t       *testing.T
	ctx     context.Context
	store   bus.Store
	env     []string
	logPath string
}

func newCommsHarness(t *testing.T) *commsHarness {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not on PATH")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not on PATH; the skill example uses it")
	}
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
	t.Cleanup(cancel)
	s, err := sqlitebus.Open(ctx, busPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.Post(ctx, bus.PostInput{Channel: loopChannel, Author: loopJudge, Text: "Review queue is open."}); err != nil {
		t.Fatal(err)
	}
	return &commsHarness{t: t, ctx: ctx, store: s, logPath: logPath, env: []string{
		"USER=" + loopUser,
		"HOME=" + filepath.Join(dir, "home"),
		"MISSION_BUS=" + busPath,
		"MISSION_VAULT=" + filepath.Join(dir, "vault"),
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}}
}

func (h *commsHarness) run(script string) (stdout, stderr string) {
	h.t.Helper()
	cmd := exec.CommandContext(h.ctx, "bash", "-c", script)
	cmd.Env = h.env
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		calls, _ := os.ReadFile(h.logPath)
		h.t.Fatalf("comms loop: %v\nmission calls (exit, argv):\n%s\nstderr:\n%s\nstdout:\n%s", err, calls, errOut.String(), out.String())
	}
	return out.String(), errOut.String()
}

func (h *commsHarness) all() []bus.Message {
	h.t.Helper()
	m, err := h.store.Read(h.ctx, bus.ReadFilter{})
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

func TestSkillCommsLoopRuns(t *testing.T) {
	h := newCommsHarness(t)
	judged := make(chan error, 1)
	go func() { judged <- judge(h.ctx, h.store, true) }()

	out, _ := h.run(commsLoop(t))
	checkLoopCalls(t, h.logPath, false)
	if err := <-judged; err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{loopJudge + ": " + judgeAsk, loopJudge + ": " + judgeVerdict} {
		if !strings.Contains(out, want+"\n") {
			t.Fatalf("loop output lacks %q:\n%s", want, out)
		}
	}
	before := h.all()
	checkLoopStore(h.ctx, t, h.store, before)

	h.run(commsLoop(t))
	checkLoopCalls(t, h.logPath, false)
	if after := h.all(); len(after) != len(before) {
		t.Fatalf("rerun stored %d new messages; idempotency keys should prevent that", len(after)-len(before))
	}
	checkLoopStore(h.ctx, t, h.store, before)
}

func TestSkillCommsLoopTimeout(t *testing.T) {
	h := newCommsHarness(t)
	script := commsLoop(t)
	if strings.Count(script, loopTimeout) != 1 {
		t.Fatalf("the comms loop should use %q exactly once:\n%s", loopTimeout, script)
	}
	_, stderr := h.run(strings.Replace(script, loopTimeout, "--timeout 200ms", 1))
	checkLoopCalls(t, h.logPath, true)
	if !strings.Contains(stderr, "wait ended: timeout") {
		t.Fatalf("stderr does not report the timeout:\n%s", stderr)
	}
	for _, m := range h.all() {
		if m.Author == loopWorker && m.Re != 0 {
			t.Fatalf("the loop replied after a timeout: %+v", m)
		}
	}
}

func checkLoopCalls(t *testing.T, logPath string, timeout bool) {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	verbs := map[string]bool{}
	timedOut := false
	for line := range strings.Lines(string(raw)) {
		code, args, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		verb := strings.Fields(args)[0]
		verbs[verb] = true
		switch {
		case code == "0":
		case timeout && verb == "wait" && code == "1":
			timedOut = true
		default:
			t.Errorf("mission %s exited %s", args, code)
		}
	}
	want := []string{"whoami", "read", "post", "wait", "reply", "inbox"}
	if timeout {
		want = []string{"whoami", "read", "post", "wait", "inbox"}
		if !timedOut {
			t.Errorf("no wait timed out; log:\n%s", raw)
		}
	}
	for _, v := range want {
		if !verbs[v] {
			t.Errorf("the comms loop never ran mission %s; log:\n%s", v, raw)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

func judge(ctx context.Context, s bus.Store, answer bool) error {
	var head int64
	for {
		messages, err := s.Read(ctx, bus.ReadFilter{Channel: loopChannel, Author: loopWorker})
		if err != nil {
			return err
		}
		for _, m := range messages {
			if m.Re != 0 || !answer {
				continue
			}
			for _, r := range []bus.PostInput{
				{Channel: alertChannel, Author: loopUser, Text: alertText, Mentions: []string{loopWorker}},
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

func checkLoopStore(ctx context.Context, t *testing.T, s bus.Store, all []bus.Message) {
	t.Helper()
	var root, thanks, alert *bus.Message
	for i, m := range all {
		switch {
		case m.Channel == alertChannel:
			alert = &all[i]
		case m.Author == loopWorker && m.Re == 0:
			root = &all[i]
		case m.Author == loopWorker:
			thanks = &all[i]
		}
	}
	if root == nil || thanks == nil || alert == nil {
		t.Fatalf("want a worker post, a worker reply, and an alert, got %+v", all)
	}
	if !slices.Equal(root.Mentions, []string{loopJudge}) || root.Labels["step"] != "S02" || root.IdempotencyKey == "" {
		t.Fatalf("worker post = %+v", *root)
	}
	if thanks.Re != root.ID || thanks.ReplyTo == 0 || thanks.IdempotencyKey == "" || !strings.Contains(thanks.Text, "pass") {
		t.Fatalf("worker reply = %+v", *thanks)
	}
	judgeInbox, err := s.Inbox(ctx, bus.InboxQuery{Actor: loopJudge, Reason: bus.ReasonMention})
	if err != nil || len(judgeInbox) != 1 || judgeInbox[0].Message.ID != root.ID {
		t.Fatalf("judge mention inbox = %+v, %v", judgeInbox, err)
	}
	inbox, err := s.Inbox(ctx, bus.InboxQuery{Actor: loopWorker})
	if err != nil || len(inbox) != 3 {
		t.Fatalf("worker inbox = %+v, %v; want the alert and the two judge replies", inbox, err)
	}
	for _, e := range inbox {
		handled := e.Message.Re == root.ID
		if handled != (e.ReadAt != nil) {
			t.Fatalf("worker inbox entry %d (%s: %q) read=%v; the loop must mark exactly the replies it handled",
				e.Message.ID, e.Reason, e.Message.Text, e.ReadAt != nil)
		}
	}
	unread, err := s.Inbox(ctx, bus.InboxQuery{Actor: loopWorker, UnreadOnly: true})
	if err != nil || len(unread) != 1 || unread[0].Message.ID != alert.ID || unread[0].Reason != bus.ReasonMention {
		t.Fatalf("worker unread inbox = %+v, %v; want only the unrelated mention", unread, err)
	}
}

var (
	docFlagRe = regexp.MustCompile(`(?:^|[^A-Za-z0-9-])(--[a-z][a-z-]*[a-z])`)
	docSpanRe = regexp.MustCompile("`([^`\n]+)`")
	docFence  = regexp.MustCompile("(?ms)^```[a-z]*\n(.*?)^```")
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

type docUsage struct {
	verb, sub, text string
	flags           []string
}

func docCommandLines(doc string) []string {
	var lines []string
	for _, block := range docFence.FindAllStringSubmatch(doc, -1) {
		for line := range strings.Lines(block[1]) {
			line = strings.TrimRight(line, "\n")
			n := len(lines)
			if n > 0 && (strings.HasSuffix(lines[n-1], `\`) || strings.HasPrefix(strings.TrimSpace(line), "[")) {
				lines[n-1] = strings.TrimSuffix(lines[n-1], `\`) + " " + strings.TrimSpace(line)
				continue
			}
			lines = append(lines, line)
		}
	}
	for _, m := range docSpanRe.FindAllStringSubmatch(docFence.ReplaceAllString(doc, ""), -1) {
		lines = append(lines, m[1])
	}
	return lines
}

func docUsages(doc string) []docUsage {
	var out []docUsage
	for _, line := range docCommandLines(doc) {
		tokens := strings.Fields(line)
		cur := -1
		start := func(i int) int {
			for i+1 < len(tokens) && tokens[i] == "--as" {
				i += 2
			}
			if i >= len(tokens) || !isBusCommand(tokens[i]) {
				cur = -1
				return i
			}
			u := docUsage{verb: tokens[i], text: line}
			if i+1 < len(tokens) {
				u.sub = tokens[i+1]
			}
			out = append(out, u)
			cur = len(out) - 1
			return i
		}
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			switch {
			case i == 0 && isBusCommand(tok):
				i = start(i)
			case strings.HasSuffix(tok, "mission") && i+1 < len(tokens):
				i = start(i + 1)
			case tok == "|" && cur >= 0 && i+1 < len(tokens) && isBusCommand(tokens[i+1]):
				i = start(i + 1)
			case tok == "|" || tok == "||" || tok == "&&" || tok == ";" || tok == "#" || tok == "then":
				cur = -1
			case cur >= 0:
				for _, f := range docFlagRe.FindAllStringSubmatch(tok, -1) {
					out[cur].flags = append(out[cur].flags, strings.TrimPrefix(f[1], "--"))
				}
				if strings.HasSuffix(tok, ")") {
					cur = -1
				}
			}
		}
	}
	return out
}

func usageProblems(name, doc string) []string {
	var problems []string
	for _, u := range docUsages(doc) {
		for _, f := range u.flags {
			if !busOptionAllowed(u.verb, u.sub, f) {
				problems = append(problems, fmt.Sprintf("%s: %s does not take --%s, in %q",
					name, busSubcommand(u.verb, u.sub), f, u.text))
			}
		}
	}
	return problems
}

func TestBusDocsMatchCLI(t *testing.T) {
	helpFlags := docFlags(busHelp)
	docs := map[string]string{
		"go/mission/README.md § Chat bus": markdownSection(t, readRepoFile(t, "go/mission/README.md"), "## Chat bus"),
		skillPath + " § Comms":            markdownSection(t, readRepoFile(t, skillPath), "## Comms"),
	}
	forms := []string{"whoami", "actors", "channels", "channels create", "post", "reply", "read", "tail",
		"wait", "inbox", "inbox mark", "inbox mark --through", "inbox follow", "inbox unfollow", "inbox follows", "attachment get"}
	for name, text := range docs {
		usages := docUsages(text)
		if len(usages) < 5 {
			t.Errorf("%s: found only %d command usages; the extractor may be broken", name, len(usages))
		}
		for _, p := range usageProblems(name, text) {
			t.Error(p)
		}
		for _, line := range docCommandLines(text) {
			tokens := strings.Fields(line)
			for i, tok := range tokens {
				if !strings.HasSuffix(tok, "mission") {
					continue
				}
				j := i + 1
				for j+1 < len(tokens) && tokens[j] == "--as" {
					j += 2
				}
				if j < len(tokens) && !isBusCommand(tokens[j]) && tokens[j] != "help" {
					t.Errorf("%s names `mission %s`, which is not a bus command, in %q", name, tokens[j], line)
				}
			}
		}
		flags := docFlags(text)
		for _, f := range flags {
			if !slices.Contains(helpFlags, f) && f != "--help" {
				t.Errorf("%s names %s, which the bus help does not", name, f)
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
	for _, p := range usageProblems("busHelp", "```\n"+busHelp+"```\n") {
		t.Error(p)
	}
}

func TestBusDocsCheckRejectsWrongOptions(t *testing.T) {
	for _, doc := range []string{
		"Run `mission tail m/x --limit 5`.",
		"```sh\nmission wait m/x --before 3 --timeout 1m\n```\n",
		"```sh\nreply=$(mission --as worker wait --re 1 --last 2)\n```\n",
		"Use `inbox --through 4`.",
		"```sh\nmission inbox follows | inbox mark 3 --limit 1\n```\n",
		"```sh\nmission read c\n    [--private]\n```\n",
	} {
		if len(usageProblems("doc", doc)) == 0 {
			t.Errorf("no problem found in %q", doc)
		}
	}
	for _, doc := range []string{
		"Run `mission tail m/x --last 5 --json`.",
		"```sh\nmission wait m/x --re 3 --after 4 --timeout 1m | jq -r .data.next --arg\n```\n",
		"Use `inbox mark --through 4` or `channels create c --private`.",
	} {
		if p := usageProblems("doc", doc); len(p) != 0 {
			t.Errorf("false problems in %q: %v", doc, p)
		}
	}
}
