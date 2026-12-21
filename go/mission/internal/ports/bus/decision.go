package bus

import (
	"strconv"
	"strings"
)

const (
	LabelOptionPrefix = "mission.option."
	LabelRecommend    = "mission.recommend"
	LabelMulti        = "mission.multi"
	LabelPick         = "mission.pick"
)

type DecisionOption struct {
	Label, Detail string
	Recommended   bool
}

func OptionLabel(n int) string { return LabelOptionPrefix + strconv.Itoa(n) }

func SplitOption(s string) (label, detail string) {
	label, detail, _ = strings.Cut(s, ";")
	return strings.TrimSpace(label), strings.TrimSpace(detail)
}

func RecommendIndex(options []string, rec string) int {
	rec = strings.TrimSpace(rec)
	if rec == "" {
		return 0
	}
	if n, err := strconv.Atoi(rec); err == nil && n >= 1 && n <= len(options) {
		return n
	}
	for i, o := range options {
		label, _ := SplitOption(o)
		if strings.EqualFold(rec, strings.TrimSpace(o)) || strings.EqualFold(rec, label) {
			return i + 1
		}
	}
	return 0
}

func DecisionOptions(m Message) (opts []DecisionOption, multi bool) {
	rec := map[int]bool{}
	for _, p := range strings.Split(m.Labels[LabelRecommend], ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
			rec[n] = true
		}
	}
	for n := 1; ; n++ {
		raw, ok := m.Labels[OptionLabel(n)]
		if !ok {
			break
		}
		label, detail := SplitOption(raw)
		opts = append(opts, DecisionOption{Label: label, Detail: detail, Recommended: rec[n]})
	}
	if len(opts) > 0 {
		return opts, m.Labels[LabelMulti] == "true"
	}
	var raw []string
	recommend := ""
	for _, line := range strings.Split(m.Text, "\n") {
		if o, ok := strings.CutPrefix(line, "- "); ok {
			raw = append(raw, o)
		} else if r, ok := strings.CutPrefix(line, "Recommendation: "); ok {
			recommend = r
		}
	}
	n := RecommendIndex(raw, recommend)
	for i, o := range raw {
		label, detail := SplitOption(o)
		opts = append(opts, DecisionOption{Label: label, Detail: detail, Recommended: i+1 == n})
	}
	return opts, false
}

func DecisionQuestion(m Message) string {
	q, _, _ := strings.Cut(m.Text, "\n- ")
	q, _, _ = strings.Cut(q, "\nRecommendation: ")
	q, _, _ = strings.Cut(q, "\nPick one or more.")
	q, _, _ = strings.Cut(q, "\nStep: ")
	for {
		f := strings.Fields(q)
		if len(f) == 0 || !strings.HasPrefix(f[0], "@") {
			break
		}
		q = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(q), f[0]))
	}
	return strings.TrimSpace(q)
}

func Picks(labels map[string]string) []int {
	var out []int
	for _, p := range strings.Split(labels[LabelPick], ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func FormatPicks(picks []int) string {
	s := make([]string, len(picks))
	for i, p := range picks {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ",")
}
