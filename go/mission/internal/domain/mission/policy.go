package mission

import (
	"path/filepath"
	"regexp"
	"strings"
)

var slugRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func ValidSlug(s string) bool { return len(s) >= 3 && len(s) <= 64 && slugRE.MatchString(s) }

func SplitHandle(h string) (string, string, error) {
	p := strings.Split(h, "/")
	if len(p) != 2 || !ValidSlug(p[0]) || !ValidSlug(p[1]) {
		return "", "", Problem("invalid_handle", "use a qualified handle such as dotfiles/vault-mission-store")
	}
	return p[0], p[1], nil
}

func MissionBranch(slug string) string { return "mission/" + slug }

func Validate(m Mission) error {
	if !ValidSlug(m.Repo) || !ValidSlug(m.Slug) {
		return Problem("invalid_slug", "repository and mission slugs must be 3–64 lowercase letters/digits/hyphens")
	}
	if m.Title == "" || m.Goal == "" || len(m.Steps) == 0 {
		return Problem("invalid_mission", "title, goal and at least one step are required")
	}
	if m.Kind != "research" && m.Kind != "implementation" {
		return Problem("invalid_mission", "kind must be research or implementation")
	}
	if e := validLabels(m.Labels, RoleCaptain, "captain_harness"); e != nil {
		return e
	}
	ids := map[string]bool{}
	for _, st := range m.Steps {
		if e := validLabels(st.Labels, RoleTrooper, "harness"); e != nil {
			return e
		}
		if !regexp.MustCompile(`^S[0-9]{2,}$`).MatchString(st.ID) || ids[st.ID] {
			return Problem("invalid_step", "step IDs must be unique S01-style IDs")
		}
		ids[st.ID] = true
		if st.Title == "" || st.Agent == "" {
			return Problem("invalid_step", "step title and agent required")
		}
		if st.Output == "" || filepath.Base(st.Output) != st.Output || strings.Contains(st.Output, "..") || st.Output == "session.jsonl" || st.Output == "session.log" || st.Output == "brief.md" {
			return Problem("invalid_output", "output must be a simple filename; session.jsonl, session.log and brief.md are reserved")
		}
		for _, name := range StepChecks(st) {
			if !KnownCheck(name) {
				if strings.HasPrefix(name, CmdCheckPrefix) {
					return Problem("invalid_check", "check %q needs a shell command after the cmd: prefix", name)
				}
				return Problem("invalid_check", "unknown check %q; use mission checks to list presets", name)
			}
		}
		if len(st.Instructions) > 8000 || len(st.Acceptance) > 8000 {
			return Problem("too_large", "step instructions and acceptance criteria are limited to 8000 characters each")
		}
	}
	if _, err := m.dependencyOrder(); err != nil {
		return err
	}
	cpids := map[string]bool{}
	after := map[string]bool{}
	for _, c := range m.Checkpoints {
		if !ids[c.After] || cpids[c.ID] || after[c.After] || c.Kind != "human" || c.Question == "" || !regexp.MustCompile(`^C[0-9]{2,}$`).MatchString(c.ID) {
			return Problem("invalid_checkpoint", "unique C01 checkpoints must reference a step, kind human, and a question")
		}
		cpids[c.ID] = true
		after[c.After] = true
	}
	return nil
}

type CheckPreset struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
}

const CmdCheckPrefix = "cmd:"

const AdvisoryCheckPrefix = "advisory:"

func Advisory(name string) (string, bool) { return strings.CutPrefix(name, AdvisoryCheckPrefix) }

func CheckCatalog() []CheckPreset {
	return []CheckPreset{{CheckNonemptyArtifact, "1", "Required: a nonempty UTF-8 result, limited to 16 MiB"}, {CheckJSONValid, "1", "Parse the result as exactly one JSON value"}, {CheckGoTest, "1", "Run go test ./... in the Go module under the attempt checkout, with a two-minute deadline"}, {CmdCheckPrefix + "<shell command>", "1", "Run the shell command in the attempt checkout, with a two-minute deadline"}, {AdvisoryCheckPrefix + "<check>", "1", "Run the check and record its verdict and log, but never block the step"}}
}

func KnownCheck(name string) bool {
	if inner, ok := Advisory(name); ok {
		return !strings.HasPrefix(inner, AdvisoryCheckPrefix) && KnownCheck(inner)
	}
	if cmd, ok := strings.CutPrefix(name, CmdCheckPrefix); ok {
		return strings.TrimSpace(cmd) != ""
	}
	for _, c := range CheckCatalog() {
		if c.Name == name {
			return true
		}
	}
	return false
}

func VerificationSummary(v Verification) string {
	required, advisory := []string{}, []string{}
	for _, r := range v.Results {
		part := r.Check + ": " + r.Verdict
		if r.Verdict == "inconclusive" && r.Summary != BlockedSummary {
			part += " (" + strings.TrimPrefix(r.Summary, r.Check+": ") + ")"
		}
		if _, ok := Advisory(r.Check); ok {
			advisory = append(advisory, part)
		} else {
			required = append(required, part)
		}
	}
	line := strings.Join(required, ", ")
	if len(advisory) > 0 {
		line += "; advisory: " + strings.Join(advisory, ", ")
	}
	return line
}
