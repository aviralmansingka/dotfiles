package ledger

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
)

const (
	checkpointNoticeEvent   = "checkpoint-notice"
	checkpointResolvedEvent = "checkpoint-resolved"
	CheckpointLabel         = "mission.checkpoint"
	HandleLabel             = "mission.handle"
	pendingNotice           = " needs your review"
)

func CheckpointSteps(m mission.Mission, cp mission.Checkpoint) []mission.Step {
	gates := map[string]bool{}
	for _, c := range m.Checkpoints {
		gates[c.After] = true
	}
	var covered []mission.Step
	for _, st := range m.Steps {
		covered = append(covered, st)
		if st.ID == cp.After {
			return covered
		}
		if gates[st.ID] {
			covered = nil
		}
	}
	return nil
}

func RetryCommand(handle, step, note string) string {
	return fmt.Sprintf("mission retry %s %s --note %q", handle, step, note)
}

func CheckpointNotice(files artifacts.Files, refs git.Refs, r mission.Record, cp mission.Checkpoint) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s%s** · %s\n%s\n\n**What to check**\n", cp.ID, pendingNotice, r.Handle, cp.Question)
	for _, st := range CheckpointSteps(r.Mission, cp) {
		fmt.Fprintf(&b, "- **%s** %s", st.ID, st.Title)
		if acceptance := strings.Join(strings.Fields(st.Acceptance), " "); acceptance != "" {
			b.WriteString(": " + acceptance)
		}
		b.WriteString("\n")
		for _, line := range stepEvidence(files, refs, r, st.ID) {
			b.WriteString("  " + line + "\n")
		}
	}
	fmt.Fprintf(&b, "\n**Approve**\n`%s`\n\n**Ask for changes** (%s starts over with your note)\n`%s`\n\nIn holotable: A approves, V asks for changes.",
		mission.AcceptCommand(r.Handle, cp.ID, "…"), cp.After, RetryCommand(r.Handle, cp.After, "what to change"))
	return b.String()
}

func homeRelative(path string) string {
	home, e := os.UserHomeDir()
	if e != nil || home == "" || home == "/" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+"/"); ok {
		return "~/" + rest
	}
	return path
}

func stepEvidence(files artifacts.Files, refs git.Refs, r mission.Record, step string) []string {
	a, e := mission.FindAttempt(&r.State, r.State.Steps[step].Attempt)
	if e != nil {
		return nil
	}
	var lines []string
	where := ""
	if a.Branch != "" {
		where = "branch `" + a.Branch + "`"
		if refs != nil && a.Cwd != "" {
			if commit, e := refs.Ref(a.Cwd, a.Branch); e == nil && len(commit) >= 7 {
				where += " @ `" + commit[:7] + "`"
			}
		}
	}
	if a.Cwd != "" {
		where = strings.TrimPrefix(where+" in worktree `"+homeRelative(a.Cwd)+"`", " in ")
	}
	if where != "" {
		lines = append(lines, where)
	}
	if a.Artifact != "" {
		path := a.Artifact
		if files != nil {
			if p, e := files.Path(r.Mission.Repo, r.Mission.Slug, filepath.ToSlash(a.Artifact)); e == nil {
				path = p
			}
		}
		lines = append(lines, "briefing `"+homeRelative(path)+"`")
	}
	for _, ev := range a.Evidence {
		lines = append(lines, "evidence `"+ev.Path+"`")
	}
	if n := len(a.Verifications); n > 0 {
		lines = append(lines, "checks: "+mission.VerificationSummary(a.Verifications[n-1]))
	}
	return lines
}

func checkpointResolution(r mission.Record, before ledgerSnapshot, cp mission.Checkpoint) string {
	for i := len(r.State.Decisions) - 1; i >= before.decisions; i-- {
		d := r.State.Decisions[i]
		if d.Checkpoint != cp.ID {
			continue
		}
		verb := "accepted"
		if d.Decision == mission.RulingRevise {
			verb = "sent back"
		}
		return fmt.Sprintf("%s %s by %s: %s", cp.ID, verb, d.Actor, d.Note)
	}
	for _, a := range r.State.Attempts {
		if !before.attempts[a.ID] && a.Step == cp.After && a.RetryNote != "" {
			return fmt.Sprintf("%s sent back%s: %s is retried: %s", cp.ID, before.voice(r), cp.After, a.RetryNote)
		}
	}
	return fmt.Sprintf("%s closed: it is now %s", cp.ID, strings.ReplaceAll(string(r.State.Checkpoints[cp.ID].Status), "_", " "))
}

func checkpointPosts(ctx context.Context, b bus.Store, r mission.Record, id string) ([]bus.Message, error) {
	channel := "m/" + r.Handle
	notices, e := b.Read(ctx, bus.ReadFilter{Channel: channel, Labels: map[string]string{CheckpointLabel: id}, Limit: 1000})
	if e != nil {
		return nil, e
	}
	events, e := b.Read(ctx, bus.ReadFilter{Channel: channel, Labels: map[string]string{"mission.event": "checkpoint-reached"}, Limit: 1000})
	if e != nil {
		return nil, e
	}
	for _, m := range events {
		if m.Labels[CheckpointLabel] == "" && strings.HasPrefix(m.Text, "checkpoint-reached: "+id+": ") {
			notices = append(notices, m)
		}
	}
	return notices, nil
}

func resolveCheckpoint(ctx context.Context, b bus.Store, r mission.Record, author string, p ledgerPost) error {
	posts, e := checkpointPosts(ctx, b, r, p.checkpoint)
	if e != nil {
		return e
	}
	var ids []int64
	for _, m := range posts {
		ids = append(ids, m.ID)
		first, rest, _ := strings.Cut(m.Text, "\n")
		if m.Labels[CheckpointLabel] == "" || !strings.Contains(first, pendingNotice) {
			continue
		}
		question, _, _ := strings.Cut(rest, "\n")
		text := "**" + p.text + "**\n" + question
		if _, e := b.Edit(ctx, author, m.ID, text, bus.AnyRevision); e != nil {
			return e
		}
	}
	if len(ids) == 0 {
		return nil
	}
	actors, e := b.Actors(ctx)
	if e != nil {
		return e
	}
	for _, a := range actors {
		if _, e := b.Done(ctx, a.ID, ids, true); e != nil {
			return e
		}
	}
	return nil
}

func checkpointNamed(m mission.Mission, id string) mission.Checkpoint {
	for _, cp := range m.Checkpoints {
		if cp.ID == id {
			return cp
		}
	}
	return mission.Checkpoint{ID: id}
}
