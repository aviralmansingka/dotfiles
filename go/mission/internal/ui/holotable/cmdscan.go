package holotable

import (
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

type shellCommand struct {
	script      string
	untagged    bool
	placeholder string
	danger      string
}

var shellLangs = []string{"bash", "sh", "shell", "zsh", "console", "shell-session", "shellsession"}

var placeholderPattern = regexp.MustCompile(`(?:^|[^<\w])(<[A-Za-z][\w.:-]*>)|(…)|\b(YOUR_[A-Z0-9_]+)\b|(\$TODO)\b`)

var dangerPatterns = []struct {
	re     *regexp.Regexp
	reason string
}{
	{regexp.MustCompile(`\brm\s+(?:-\S*\s+)*-[a-zA-Z]*[rR]|\brm\s+(?:\S+\s+)*--recursive\b`), "deletes files recursively"},
	{regexp.MustCompile(`\bgit\s+push\b.*\s(?:--force(?:-with-lease)?\b|-f\b|\+\S)`), "rewrites remote history"},
	{regexp.MustCompile(`\bgit\s+reset\s+.*--hard\b`), "discards local changes"},
	{regexp.MustCompile(`\bgit\s+clean\s+-[a-zA-Z]*f`), "deletes untracked files"},
	{regexp.MustCompile(`\bgit\s+branch\s+.*-D\b`), "deletes a branch"},
	{regexp.MustCompile(`\bdd\s+.*\bof=`), "writes raw bytes to a file or device"},
	{regexp.MustCompile(`\bmkfs(?:\.\w+)?\b`), "formats a filesystem"},
	{regexp.MustCompile(`\bsudo\b`), "runs as root"},
	{regexp.MustCompile(`\b(?:curl|wget)\b[^|]*\|\s*(?:sudo\s+)?(?:ba|z)?sh\b`), "pipes a download into a shell"},
	{regexp.MustCompile(`\bkubectl\s+delete\b`), "deletes cluster resources"},
	{regexp.MustCompile(`\bterraform\s+(?:apply|destroy)\b`), "changes infrastructure"},
}

func shellCommands(markdown string) []shellCommand {
	src := []byte(markdown)
	var out []shellCommand
	ast.Walk(mdParser.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		fence, ok := n.(*ast.FencedCodeBlock)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		lang := strings.ToLower(string(fence.Language(src)))
		var lines []string
		for i := range fence.Lines().Len() {
			seg := fence.Lines().At(i)
			lines = append(lines, strings.TrimRight(string(seg.Value(src)), "\r\n"))
		}
		switch {
		case lang == "":
			if script := joinScript(lines); script != "" {
				out = append(out, classify(shellCommand{script: script, untagged: true}))
			}
		case !slices.Contains(shellLangs, lang):
		case slices.ContainsFunc(lines, isPrompt):
			for _, script := range promptScripts(lines) {
				out = append(out, classify(shellCommand{script: script}))
			}
		default:
			if script := joinScript(lines); script != "" {
				out = append(out, classify(shellCommand{script: script}))
			}
		}
		return ast.WalkSkipChildren, nil
	})
	return out
}

func joinScript(lines []string) string {
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func isPrompt(line string) bool {
	return strings.HasPrefix(line, "$ ") || line == "$"
}

func promptScripts(lines []string) []string {
	var scripts []string
	var cur []string
	open := false
	flush := func() {
		if script := joinScript(cur); script != "" {
			scripts = append(scripts, script)
		}
		cur, open = nil, false
	}
	for _, line := range lines {
		switch {
		case isPrompt(line):
			flush()
			cur, open = []string{strings.TrimPrefix(strings.TrimPrefix(line, "$"), " ")}, true
		case open && (strings.HasSuffix(cur[len(cur)-1], "\\") || strings.HasPrefix(line, "> ")):
			cur = append(cur, strings.TrimPrefix(line, "> "))
		default:
			open = false
		}
	}
	flush()
	return scripts
}

func classify(c shellCommand) shellCommand {
	c.placeholder = placeholderIn(c.script)
	c.danger = ""
	for _, d := range dangerPatterns {
		if d.re.MatchString(c.script) {
			c.danger = d.reason
			break
		}
	}
	return c
}

func placeholderIn(script string) string {
	m := placeholderPattern.FindStringSubmatch(script)
	for _, g := range m[min(1, len(m)):] {
		if g != "" {
			return g
		}
	}
	return ""
}
