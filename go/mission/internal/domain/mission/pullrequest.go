package mission

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
)

type PullRequest struct {
	URL    string `yaml:"url,omitempty" json:"url,omitempty"`
	Number int    `yaml:"number,omitempty" json:"number,omitempty"`
	Branch string `yaml:"branch" json:"branch"`
	Base   string `yaml:"base" json:"base"`
	At     string `yaml:"at" json:"at"`
	Error  string `yaml:"error,omitempty" json:"error,omitempty"`
}

type StepCommit struct {
	Step    string
	Subject string
	Body    string
}

const pullRequestBodyLimit = 60000

func PullRequestCommand(handle string) string { return "mission pr " + handle }

func (s State) PullRequestURL() string {
	if s.PullRequest == nil {
		return ""
	}
	return s.PullRequest.URL
}

func (s State) PullRequestFailed() bool { return s.PullRequest != nil && s.PullRequest.Error != "" }

func (r Record) Shippable() bool {
	return (r.State.Status == StatusMerging || r.State.Status == StatusSucceeded) && r.Mission.Kind == "implementation" && r.State.Runtime != nil
}

func (s *State) OpenedPullRequest(pr PullRequest) {
	pr.At, pr.Error = Now(), ""
	s.PullRequest = &pr
}

func (s *State) MissedPullRequest(branch, base, reason string) {
	s.PullRequest = &PullRequest{Branch: branch, Base: base, At: Now(), Error: reason}
}

func (s *State) Pushed(reason string) bool {
	if s.PullRequest.Error == reason {
		return false
	}
	pr := *s.PullRequest
	pr.Error = reason
	s.PullRequest = &pr
	return true
}

func (b RuntimeBinding) PullRequestBase() string { return cmp.Or(b.Base, "main") }

func PullRequestBody(m Mission, commits []StepCommit, template string) string {
	goal := strings.TrimSpace(m.Goal)
	headings := templateHeadings(template)
	body := ""
	if len(headings) == 0 {
		body = goal + "\n\n" + stepSections(commits, "## ")
	} else {
		body = fillTemplate(headings, goal, commits)
	}
	return clip(strings.TrimSpace(body), pullRequestBodyLimit) + "\n"
}

func fillTemplate(headings []string, goal string, commits []StepCommit) string {
	steps := 0
	for i, h := range headings {
		if i > 0 && stepsHeading.MatchString(h) {
			steps = i
			break
		}
	}
	var b strings.Builder
	for i, h := range headings {
		b.WriteString(h + "\n\n")
		if i == 0 {
			b.WriteString(goal + "\n\n")
		}
		switch {
		case i == steps:
			depth := len(h) - len(strings.TrimLeft(h, "#"))
			b.WriteString(stepSections(commits, strings.Repeat("#", min(depth+1, 6))+" "))
		case i > 0 && checksHeading.MatchString(h):
			for _, c := range commits {
				if _, checks, _ := splitStepMessage(c.Body); len(checkVerdicts(checks)) > 0 {
					fmt.Fprintf(&b, "%s %s\n\n%s\n\n", c.Step, c.Subject, strings.Join(checkVerdicts(checks), "\n"))
				}
			}
		case i > 0:
			b.WriteString("See the mission steps in this description.\n\n")
		}
	}
	return b.String()
}

var (
	stepsHeading  = regexp.MustCompile(`(?i)change|detail|what|how|implementation`)
	checksHeading = regexp.MustCompile(`(?i)test|verif|check|validat`)
	atxHeading    = regexp.MustCompile(`^#{1,6} +\S`)
)

func templateHeadings(template string) []string {
	var out []string
	fenced := false
	for _, line := range strings.Split(template, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
		}
		if !fenced && atxHeading.MatchString(line) {
			out = append(out, line)
		}
	}
	return out
}

func stepSections(commits []StepCommit, heading string) string {
	var b strings.Builder
	for _, c := range commits {
		summary, checks, evidence := splitStepMessage(c.Body)
		fmt.Fprintf(&b, "%s%s: %s\n\n", heading, c.Step, c.Subject)
		if summary != "" {
			b.WriteString(summary + "\n\n")
		}
		if verdicts := checkVerdicts(checks); len(verdicts) > 0 {
			b.WriteString("**Checks**\n\n" + strings.Join(verdicts, "\n") + "\n\n")
		}
		if evidence != "" {
			b.WriteString("**Evidence**\n\n" + evidence + "\n\n")
		}
	}
	return b.String()
}

func splitStepMessage(body string) (summary, checks, evidence string) {
	summary = body
	if i := strings.LastIndex(summary, "\n\nEvidence\n"); i >= 0 {
		summary, evidence = summary[:i], strings.TrimSpace(summary[i+len("\n\nEvidence\n"):])
	}
	if i := strings.Index(summary, "\n\nChecks\n"); i >= 0 {
		summary, checks = summary[:i], strings.Trim(summary[i+len("\n\nChecks\n"):], "\n")
	}
	return strings.TrimSpace(summary), checks, evidence
}

func checkVerdicts(checks string) []string {
	var out, command []string
	decided := false
	for _, line := range strings.Split(checks, "\n") {
		if line == "" {
			command, decided = nil, false
			continue
		}
		if decided {
			continue
		}
		text := strings.TrimSpace(line)
		if verdict, ok := strings.CutPrefix(text, "Verdict: "); ok && len(command) > 0 {
			name := command[0]
			if len(command) > 1 {
				name += " …"
			}
			out = append(out, "- "+codeSpan(name)+": "+verdict)
			decided = true
			continue
		}
		command = append(command, text)
	}
	return out
}

func codeSpan(text string) string {
	fence := "`"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	if len(fence) > 1 {
		return fence + " " + text + " " + fence
	}
	return fence + text + fence
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "\n\n… cut here; the commits on the mission branch hold the rest."
}
