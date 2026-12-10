package main

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

const artifactLimit = 16 << 20

type briefing struct {
	text     string
	sections map[string]string
}

func briefingHeading(title string) bool {
	switch title {
	case "outcome", "summary", "changes", "evidence", "cause", "what was tried", "next time", "checks", "additional evidence":
		return true
	}
	return false
}

func parseBriefing(text string) briefing {
	b := briefing{sections: map[string]string{}}
	var content, section strings.Builder
	name, level, fence, skip := "", 0, "", 0
	for _, line := range strings.Split(text, "\n") {
		if fence != "" {
			if strings.HasPrefix(strings.TrimSpace(line), fence) {
				fence = ""
			}
		} else if trimmed := strings.TrimLeft(line, " "); len(line)-len(trimmed) < 4 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
		} else if heading := strings.TrimLeft(line, "#"); len(line)-len(heading) >= 1 && len(line)-len(heading) <= 6 && strings.HasPrefix(heading, " ") {
			depth := len(line) - len(heading)
			title := strings.ToLower(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(heading), "#")))
			if skip != 0 && depth > skip {
				continue
			}
			skip = 0
			if level == 0 || depth <= level || briefingHeading(title) {
				if name != "" {
					b.sections[name] = strings.TrimSpace(section.String())
				}
				section.Reset()
				name, level = title, depth
				if name == "checks" {
					skip = depth
				}
			} else {
				section.WriteString(line + "\n")
			}
			if skip == 0 {
				content.WriteString(line + "\n")
			}
			continue
		}
		section.WriteString(line + "\n")
		if skip == 0 {
			content.WriteString(line + "\n")
		}
	}
	if name != "" {
		b.sections[name] = strings.TrimSpace(section.String())
	}
	b.text = strings.TrimSpace(content.String()) + "\n"
	return b
}

func readBriefing(path, verb string) (*briefing, error) {
	if path == "" {
		return nil, mission.Problem("usage", "%s needs --brief FILE", verb)
	}
	data, e := platform.BoundedFile(path, artifactLimit)
	if os.IsNotExist(e) {
		return nil, mission.Problem("missing_artifact", "briefing file %s does not exist", path)
	}
	if e != nil {
		return nil, mission.Problem("invalid_briefing", "read briefing %s: %v", path, e)
	}
	if !utf8.Valid(data) {
		return nil, mission.Problem("invalid_briefing", "briefing must be UTF-8")
	}
	b := parseBriefing(string(data))
	required := []string{"Outcome", "Summary", "Changes", "Evidence"}
	if verb == "fail" {
		required = append(required, "Cause", "What was tried", "Next time")
	}
	var missing []string
	for _, name := range required {
		if b.sections[strings.ToLower(name)] == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return nil, mission.Problem("invalid_briefing", "briefing needs nonempty sections: %s", strings.Join(missing, ", "))
	}
	return &b, nil
}

func (s *App) writeBriefing(r mission.Record, a *mission.Attempt, text string) error {
	p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	if e != nil {
		return e
	}
	if len(text) > artifactLimit {
		return mission.Problem("too_large", "briefing exceeds 16 MiB")
	}
	if e = platform.AtomicWrite(p, []byte(text)); e != nil {
		return e
	}
	a.Briefing = true
	return nil
}

func checkBriefing(run mission.Verification, logs [][]byte) string {
	var b strings.Builder
	b.WriteString("\n## Checks\n")
	for i, res := range run.Results {
		name, advisory := mission.Advisory(res.Check)
		command := strings.TrimPrefix(name, mission.CmdCheckPrefix)
		if name == mission.CheckGoTest {
			command = "go test ./..."
		}
		if advisory {
			command += " (advisory)"
		}
		fmt.Fprintf(&b, "\n    %s\n    Verdict: %s\n", strings.ReplaceAll(command, "\n", "\n    "), res.Verdict)
		if len(logs[i]) != 0 {
			output := strings.ToValidUTF8(strings.ReplaceAll(string(logs[i]), "\x00", "�"), "�")
			lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
			fmt.Fprintf(&b, "    %s\n", strings.Join(lines[max(0, len(lines)-20):], "\n    "))
		} else {
			fmt.Fprintf(&b, "    %s\n", strings.ReplaceAll(res.Summary, "\n", "\n    "))
		}
	}
	return b.String()
}
