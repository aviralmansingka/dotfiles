package specmd

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/domain/mission"
)

type Page struct {
	Title  string
	Body   string
	Labels mission.Labels
}

const (
	goalHeading       = "## Goal"
	briefHeading      = "## Brief"
	needsHeading      = "## Needs"
	needsNothing      = "none"
	acceptanceHeading = "## Acceptance"
	checksHeading     = "## Checks"
	separator         = " · "
)

var keyed = regexp.MustCompile(`^\s*([SC]\d{2,})\s*(?:·|:|-|–|—)\s*(.*?)\s*$`)

func Key(title string) (key, rest string) {
	m := keyed.FindStringSubmatch(title)
	if m == nil {
		return "", strings.TrimSpace(title)
	}
	return m[1], m[2]
}

func MissionPage(m mission.Mission) Page {
	var b strings.Builder
	b.WriteString(goalHeading + "\n" + strings.TrimSpace(m.Goal) + "\n")
	if body := strings.TrimSpace(m.Body); body != "" {
		b.WriteString("\n" + briefHeading + "\n" + body + "\n")
	}
	labels := mission.Labels{}
	maps.Copy(labels, m.Labels)
	if m.Kind != "" {
		labels["kind"] = m.Kind
	}
	return Page{Title: strings.TrimSpace(m.Title), Body: b.String(), Labels: labels}
}

func ParseMission(p Page, m *mission.Mission) {
	sections := split(p.Body, goalHeading, briefHeading)
	m.Title = strings.TrimSpace(p.Title)
	m.Goal = strings.TrimSpace(sections[""] + "\n" + sections[goalHeading])
	m.Body = strings.TrimSpace(sections[briefHeading])
	if _, ok := sections[goalHeading]; !ok {
		m.Goal, m.Body = freeform(m.Title, sections[""], m.Body)
	}
	m.Labels = mission.Labels{}
	m.Kind = ""
	for k, v := range p.Labels {
		if k == "kind" {
			m.Kind = v
			continue
		}
		m.Labels[k] = v
	}
	if len(m.Labels) == 0 {
		m.Labels = nil
	}
}

func freeform(title, text, brief string) (goal, body string) {
	text = strings.TrimSpace(text)
	first, rest, _ := strings.Cut(text, "\n\n")
	if first == "" || strings.Contains(first, "\n") || strings.ContainsAny(first[:1], "#-*>|`<[!") {
		first, rest = title, text
	}
	return first, strings.TrimSpace(rest + "\n\n" + brief)
}

func SameText(p Page, m mission.Mission) bool {
	var got mission.Mission
	ParseMission(p, &got)
	return got.Goal == strings.TrimSpace(m.Goal) && got.Body == strings.TrimSpace(m.Body)
}

func WholeStep() mission.Step {
	return mission.Step{ID: "S01", Title: "Resolve the issue", Checks: []string{"nonempty-artifact"},
		Instructions: "The issue lists no steps, so do all of it. The shared mission context below is the issue."}
}

func Whole(m mission.Mission) bool {
	if len(m.Steps) != 1 || len(m.Checkpoints) != 0 {
		return false
	}
	st, whole := m.Steps[0], WholeStep()
	return st.ID == whole.ID && st.Title == whole.Title && st.Instructions == whole.Instructions && st.Acceptance == "" &&
		len(st.Labels) == 0 && slices.Equal(mission.StepChecks(st), whole.Checks)
}

func StepPage(st mission.Step) Page {
	var parts []string
	if s := strings.TrimSpace(st.Instructions); s != "" {
		parts = append(parts, s)
	}
	if st.Needs != nil {
		lines := []string{needsHeading}
		for _, need := range st.Needs {
			lines = append(lines, "- "+need)
		}
		if len(st.Needs) == 0 {
			lines = append(lines, "- "+needsNothing)
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	if s := strings.TrimSpace(st.Acceptance); s != "" {
		parts = append(parts, acceptanceHeading+"\n"+s)
	}
	if len(st.Checks) > 0 {
		lines := []string{checksHeading}
		for _, c := range st.Checks {
			lines = append(lines, "- "+code(c))
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	body := strings.Join(parts, "\n\n")
	if body != "" {
		body += "\n"
	}
	return Page{Title: st.ID + separator + strings.TrimSpace(st.Title), Body: body, Labels: maps.Clone(st.Labels)}
}

func ParseStep(p Page) mission.Step {
	key, title := Key(p.Title)
	sections := split(p.Body, needsHeading, acceptanceHeading, checksHeading)
	st := mission.Step{ID: key, Title: title, Instructions: strings.TrimSpace(sections[""]), Acceptance: strings.TrimSpace(sections[acceptanceHeading])}
	for _, item := range items(sections[checksHeading]) {
		if c := uncode(item); c != "" {
			st.Checks = append(st.Checks, c)
		}
	}
	for _, item := range items(sections[needsHeading]) {
		if st.Needs == nil {
			st.Needs = mission.Needs{}
		}
		if need, _ := Key(uncode(item)); need != "" {
			st.Needs = append(st.Needs, need)
		} else if !strings.EqualFold(uncode(item), needsNothing) {
			st.Needs = append(st.Needs, uncode(item))
		}
	}
	if len(p.Labels) > 0 {
		st.Labels = maps.Clone(p.Labels)
	}
	return st
}

func items(section string) []string {
	var out []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		item, ok := strings.CutPrefix(line, "- ")
		if !ok {
			item, ok = strings.CutPrefix(line, "* ")
		}
		if ok {
			out = append(out, item)
		}
	}
	return out
}

func CheckpointPage(cp mission.Checkpoint) Page {
	body := "After: " + cp.After + "\n"
	if cp.Kind != "" && cp.Kind != "human" {
		body += "Kind: " + cp.Kind + "\n"
	}
	return Page{Title: cp.ID + separator + strings.TrimSpace(cp.Question), Body: body}
}

func ParseCheckpoint(p Page) mission.Checkpoint {
	key, question := Key(p.Title)
	cp := mission.Checkpoint{ID: key, Question: question, Kind: "human"}
	for _, line := range strings.Split(p.Body, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "after":
			cp.After = strings.TrimSpace(v)
		case "kind":
			cp.Kind = strings.TrimSpace(v)
		}
	}
	return cp
}

func split(body string, headings ...string) map[string]string {
	out := map[string]string{}
	current, rank := "", -1
	fence := ""
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if fence == "" {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				fence = trimmed[:3]
			} else if i := heading(trimmed, headings); i > rank {
				current, rank = headings[i], i
				continue
			}
		} else if strings.HasPrefix(trimmed, fence) {
			fence = ""
		}
		out[current] += line + "\n"
	}
	return out
}

func heading(line string, headings []string) int {
	for i, h := range headings {
		if strings.EqualFold(line, h) {
			return i
		}
	}
	return -1
}

func code(text string) string {
	if !strings.Contains(text, "`") {
		return "`" + text + "`"
	}
	fence := "``"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + " " + text + " " + fence
}

func uncode(text string) string {
	text = strings.TrimSpace(text)
	n := len(text) - len(strings.TrimLeft(text, "`"))
	if n > 0 && strings.HasSuffix(text, strings.Repeat("`", n)) && len(text) >= 2*n {
		text = text[n : len(text)-n]
		if n > 1 {
			text = strings.TrimSpace(text)
		}
	}
	return strings.TrimSpace(text)
}

type canonicalStep struct {
	ID           string         `yaml:"id"`
	Title        string         `yaml:"title"`
	Needs        mission.Needs  `yaml:"needs,omitempty"`
	Labels       mission.Labels `yaml:"labels,omitempty"`
	Checks       []string       `yaml:"checks"`
	Instructions string         `yaml:"instructions,omitempty"`
	Acceptance   string         `yaml:"acceptance,omitempty"`
}

type canonical struct {
	Title       string               `yaml:"title"`
	Goal        string               `yaml:"goal"`
	Kind        string               `yaml:"kind"`
	Labels      mission.Labels       `yaml:"labels,omitempty"`
	Body        string               `yaml:"body"`
	Steps       []canonicalStep      `yaml:"steps"`
	Checkpoints []mission.Checkpoint `yaml:"checkpoints,omitempty"`
}

func Hash(m mission.Mission) string {
	c := canonical{Title: strings.TrimSpace(m.Title), Goal: strings.TrimSpace(m.Goal), Kind: m.Kind, Body: strings.TrimSpace(m.Body)}
	if len(m.Labels) > 0 {
		c.Labels = m.Labels
	}
	for _, st := range m.Steps {
		cs := canonicalStep{ID: st.ID, Title: strings.TrimSpace(st.Title), Needs: st.Needs, Checks: mission.StepChecks(st),
			Instructions: strings.TrimSpace(st.Instructions), Acceptance: strings.TrimSpace(st.Acceptance)}
		if len(st.Labels) > 0 {
			cs.Labels = st.Labels
		}
		c.Steps = append(c.Steps, cs)
	}
	for _, cp := range m.Checkpoints {
		if cp.Kind == "" {
			cp.Kind = "human"
		}
		c.Checkpoints = append(c.Checkpoints, cp)
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		panic(err)
	}
	return mission.Digest(b)
}

type Entry struct {
	Key        string
	Checkpoint bool
	Page       Page
}

func Layout(m mission.Mission) []Entry {
	var out []Entry
	if Whole(m) {
		return nil
	}
	placed := map[string]bool{}
	for _, st := range m.Steps {
		out = append(out, Entry{Key: st.ID, Page: StepPage(st)})
		for _, cp := range m.Checkpoints {
			if cp.After == st.ID && !placed[cp.ID] {
				out = append(out, Entry{Key: cp.ID, Checkpoint: true, Page: CheckpointPage(cp)})
				placed[cp.ID] = true
			}
		}
	}
	for _, cp := range m.Checkpoints {
		if !placed[cp.ID] {
			out = append(out, Entry{Key: cp.ID, Checkpoint: true, Page: CheckpointPage(cp)})
		}
	}
	return out
}

func SameWords(a, b mission.Mission) bool { return Hash(words(a)) == Hash(words(b)) }

func words(m mission.Mission) mission.Mission {
	plain := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				return r
			}
			return -1
		}, s)
	}
	m.Goal, m.Body = plain(m.Goal), plain(m.Body)
	m.Steps = slices.Clone(m.Steps)
	for i := range m.Steps {
		m.Steps[i].Instructions, m.Steps[i].Acceptance = plain(m.Steps[i].Instructions), plain(m.Steps[i].Acceptance)
	}
	return m
}

func Diff(ours, theirs mission.Mission) []mission.SpecChange {
	a, b := parts(ours), parts(theirs)
	var out []mission.SpecChange
	for _, p := range a {
		if other := find(b, p.name); other != p.text {
			out = append(out, mission.SpecChange{Part: p.name, Mission: p.text, Tracker: other})
		}
	}
	for _, p := range b {
		if !slices.ContainsFunc(a, func(q part) bool { return q.name == p.name }) {
			out = append(out, mission.SpecChange{Part: p.name, Tracker: p.text})
		}
	}
	if len(out) == 0 {
		out = append(out, mission.SpecChange{Part: "Order", Mission: names(a), Tracker: names(b)})
	}
	return out
}

type part struct{ name, text string }

func find(all []part, name string) string {
	for _, p := range all {
		if p.name == name {
			return p.text
		}
	}
	return ""
}

func names(all []part) string {
	var out []string
	for _, p := range all {
		out = append(out, p.name)
	}
	return strings.Join(out, ", ")
}

func parts(m mission.Mission) []part {
	labels := func(l mission.Labels) string {
		var out []string
		for k, v := range l {
			out = append(out, k+":"+v)
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	out := []part{{"Title", strings.TrimSpace(m.Title)}, {"Goal", strings.TrimSpace(m.Goal)}, {"Brief", strings.TrimSpace(m.Body)},
		{"Kind", m.Kind}, {"Labels", labels(m.Labels)}}
	m.Steps = slices.Clone(m.Steps)
	for i := range m.Steps {
		m.Steps[i].Checks = mission.StepChecks(m.Steps[i])
	}
	for _, e := range Layout(m) {
		_, title := Key(e.Page.Title)
		text := strings.TrimSpace(title + "\n\n" + strings.TrimSpace(e.Page.Body))
		if l := labels(e.Page.Labels); l != "" {
			text += "\n\nLabels: " + l
		}
		out = append(out, part{e.Key, text})
	}
	return out
}
