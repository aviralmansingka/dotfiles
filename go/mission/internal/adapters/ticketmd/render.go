package ticketmd

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
)

const (
	begin = "<!-- mission:begin -->"
	end   = "<!-- mission:end -->"
)

var localPath = regexp.MustCompile("(^|[\\s`'\"(=:\\[])(?:~?/|[A-Za-z]:[\\\\/])[^/\\s`'\"():,][^\\s`'\"():,]*")

func public(text string) string {
	text = strings.ReplaceAll(text, "<!-- mission:", "&lt;!-- mission:")
	return localPath.ReplaceAllString(text, "$1[local path]")
}

func code(text string) string {
	if text == "" {
		return "—"
	}
	if !strings.Contains(text, "`") {
		return "`" + text + "`"
	}
	fence := "``"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + " " + text + " " + fence
}

func check(raw string) (name, policy, command string) {
	name, advisory := mission.Advisory(raw)
	policy = "required"
	if advisory {
		policy = "advisory"
	}
	switch name {
	case mission.CheckNonemptyArtifact:
		command = "nonempty UTF-8 result"
	case mission.CheckJSONValid:
		command = "one valid JSON value"
	case mission.CheckGoTest:
		command = code("go test ./...")
	default:
		if cmd, ok := strings.CutPrefix(name, mission.CmdCheckPrefix); ok {
			name, command = "cmd", code(strings.ReplaceAll(strings.TrimSpace(cmd), "\n", " "))
		}
	}
	return code(name), policy, command
}

func box(done bool) string {
	if done {
		return "[x]"
	}
	return "[ ]"
}

func crew(labels mission.Labels) string {
	var parts []string
	for _, key := range []string{"role", "group", "harness", "model"} {
		if labels[key] != "" {
			parts = append(parts, labels[key])
		}
	}
	return cmp.Or(strings.Join(parts, " · "), "default")
}

func extraLabels(labels mission.Labels, shown ...string) string {
	var parts []string
	for key, value := range labels {
		switch key {
		case "state", "role", "group", "harness", "model":
			continue
		}
		if !slices.Contains(shown, key) {
			parts = append(parts, code(key+"="+value))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, " · ")
}

func section(brief, title string) string {
	var lines strings.Builder
	depth := 0
	for line := range strings.Lines(brief) {
		trimmed := strings.TrimSpace(line)
		heading := strings.TrimLeft(trimmed, "#")
		level := len(trimmed) - len(heading)
		if level > 0 && strings.HasPrefix(heading, " ") {
			if depth > 0 && level <= depth {
				break
			}
			if strings.EqualFold(strings.Trim(heading, " :"), title) {
				depth = level
				continue
			}
		}
		if depth > 0 {
			lines.WriteString(line)
		}
	}
	return cmp.Or(strings.TrimSpace(lines.String()), "None specified.")
}

func block(r tracker.Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Why\n\n%s\n\n## Status\n\n**%s** · retry %s · current step %s · captain %s · last result %s",
		r.Goal, r.State, cmp.Or(r.Labels["retry"], "—"), cmp.Or(r.Labels["current_step"], "—"), cmp.Or(r.Labels["captain"], "—"), cmp.Or(r.Labels["last_result"], "—"))
	if interval := r.Labels["update_every"]; interval != "" {
		fmt.Fprintf(&b, " · updates every %s", interval)
	}
	if count := r.Labels["evidence_count"]; count != "" {
		fmt.Fprintf(&b, " · evidence %s", count)
	}
	if labels := extraLabels(r.Labels, "retry", "current_step", "captain", "last_result", "update_every", "evidence_count"); labels != "" {
		fmt.Fprintf(&b, "\n\nLabels: %s", labels)
	}
	b.WriteString("\n\n## Steps\n\n")
	for _, st := range r.Steps {
		fmt.Fprintf(&b, "- %s **%s · %s**\n", box(st.State == "passed" || st.State == "merged"), st.ID, st.Title)
		if len(st.Needs) > 0 {
			fmt.Fprintf(&b, "  - Needs: %s\n", strings.Join(st.Needs, ", "))
		}
		if st.Instructions != "" {
			fmt.Fprintf(&b, "  - Builds: %s\n", strings.ReplaceAll(st.Instructions, "\n", "\n    "))
		}
		fmt.Fprintf(&b, "  - Crew: %s\n", crew(st.Labels))
		if labels := extraLabels(st.Labels); labels != "" {
			fmt.Fprintf(&b, "  - Labels: %s\n", labels)
		}
		if st.Acceptance != "" {
			fmt.Fprintf(&b, "  - Done when: %s\n", strings.ReplaceAll(st.Acceptance, "\n", "\n    "))
		}
		b.WriteString("  - Checks:\n")
		for _, raw := range st.Checks {
			name, policy, cmd := check(raw)
			fmt.Fprintf(&b, "    - %s (%s): %s\n", name, policy, cmd)
		}
		fmt.Fprintf(&b, "  - Evidence: %s\n", code(st.Output))
	}
	b.WriteString("\n## Checkpoints\n\n")
	if len(r.Checkpoints) == 0 {
		b.WriteString("None.\n")
	}
	for _, cp := range r.Checkpoints {
		fmt.Fprintf(&b, "- %s **%s** after %s: %s\n", box(cp.State == "accepted"), cp.ID, cp.After, cp.Question)
	}
	for _, title := range []string{"Depends on", "Scope fence"} {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", title, section(r.Body, title))
	}
	fmt.Fprintf(&b, "\n<!-- spec_hash: %s -->\n", r.SpecHash)
	return begin + "\n" + public(b.String()) + end
}

func Body(r tracker.Record, previous string) string {
	body, _, _ := Render(r, previous)
	return body
}

var specLine = regexp.MustCompile(`\n<!-- spec_hash: [^\n]* -->`)

func replaceUnmarked(previous, lastHash, next string) string {
	i := strings.LastIndex(previous, "## Why\n\n")
	if i < 0 {
		return ""
	}
	marker := specLine.FindStringIndex(previous[i:])
	if marker == nil {
		return ""
	}
	j := i + marker[1]
	if mission.Digest([]byte(begin+"\n"+previous[i:j]+"\n"+end)) != lastHash {
		return ""
	}
	return strings.TrimSuffix(previous[:i], begin+"\n") + next + strings.TrimPrefix(previous[j:], "\n"+end)
}

func Render(r tracker.Record, previous string) (body, hash, repairComment string) {
	next := block(r)
	hash = mission.Digest([]byte(next))
	var oldHash string
	i := strings.Index(previous, begin)
	if i >= 0 {
		if old, after, ok := strings.Cut(previous[i:], end); ok {
			i += strings.LastIndex(old, begin)
			oldHash = mission.Digest([]byte(previous[i : len(previous)-len(after)]))
			body = previous[:i] + next + after
		}
	}
	if body == "" && r.Ticket != nil {
		body = replaceUnmarked(previous, r.Ticket.BlockHash, next)
	}
	if body == "" {
		if previous != "" {
			previous += "\n\n"
		}
		body = previous + next
	}
	if r.Ticket != nil && r.Ticket.BlockHash != "" && r.Ticket.BlockHash != oldHash {
		repairComment = "Restored the mission block from the vault. Keep hand-written notes outside the block."
	}
	return body, hash, repairComment
}

func stepResult(e tracker.Event) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### %s %s\n\n%s", e.Step, strings.TrimPrefix(e.Kind, "step-"), e.Briefing)
	if len(e.Results) > 0 {
		b.WriteString("\n\n| Check | Command | Policy | Verdict | Duration | Log hash |\n| --- | --- | --- | --- | --- | --- |")
		for _, result := range e.Results {
			name, policy, cmd := check(result.Check)
			var hash string
			if len(result.Evidence) > 0 {
				hash = result.Evidence[0].Hash
			}
			fmt.Fprintf(&b, "\n| %s | %s | %s | %s | %s | %s |", name, strings.ReplaceAll(cmd, "|", `\|`), policy, result.Verdict, result.Duration, code(hash))
		}
	}
	if len(e.Evidence) > 0 {
		b.WriteString("\n\n**Evidence**\n")
		for _, file := range e.Evidence {
			fmt.Fprintf(&b, "\n- %s · %s", code(path.Base(strings.ReplaceAll(file.Path, `\`, "/"))), code(file.Hash))
		}
	}
	fmt.Fprintf(&b, "\n\nCommit %s · harness %s · model %s", code(e.Commit), cmp.Or(e.Harness, "—"), cmp.Or(e.Model, "—"))
	if e.Kind == "step-failed" && e.Excerpt != "" {
		fmt.Fprintf(&b, "\n\n**Log excerpt**\n\n    %s", strings.ReplaceAll(e.Excerpt, "\n", "\n    "))
	}
	return b.String()
}

var lifecycle = map[string]string{
	"define": "defined", "start": "started", "stop": "stopped", "resume": "resumed",
	"retry": "retry", "succeeded": "succeeded", "failed": "failed", "canceled": "canceled",
}

func Comment(r tracker.Record, e tracker.Event) string {
	var text string
	switch e.Kind {
	case "claim":
		text = fmt.Sprintf("**%s claimed** by %s · harness %s · model %s · machine %s", e.Step, e.Actor, e.Harness, e.Model, e.Machine)
	case "step-completed", "step-failed":
		return public(stepResult(e))
	case "checkpoint-decided":
		text = fmt.Sprintf("**%s: %s** · covers %s", e.Checkpoint, e.Decision, code(e.EvidenceHash))
	default:
		verb, ok := lifecycle[e.Kind]
		if !ok {
			return ""
		}
		text = fmt.Sprintf("**Mission %s** · %s", verb, r.Handle)
		if e.Kind == "failed" && e.Briefing != "" {
			text += "\n\n" + e.Briefing
		}
	}
	if e.Note != "" {
		text += "\n\n" + e.Note
	}
	return public(text)
}
