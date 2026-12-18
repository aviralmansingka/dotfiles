package bus

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	MatchOpen  = "«"
	MatchClose = "»"
	HasFile    = "file"
	HasLink    = "link"
)

type SearchQuery struct {
	Text    string
	Channel string
	From    string
	Before  time.Time
	After   time.Time
	Has     []string
	Limit   int
}

type SearchHit struct {
	Message Message `json:"message"`
	Snippet string  `json:"snippet,omitempty"`
}

func ValidSearch(q SearchQuery) error {
	if q.Channel != "" {
		if err := ValidChannel(q.Channel); err != nil {
			return err
		}
	}
	if q.From != "" {
		if err := ValidActor(q.From); err != nil {
			return err
		}
	}
	for _, h := range q.Has {
		if h != HasFile && h != HasLink {
			return fmt.Errorf("%w: has:%s (want has:file or has:link)", ErrInvalid, h)
		}
	}
	if q.Limit < 0 {
		return fmt.Errorf("%w: limit %d", ErrInvalid, q.Limit)
	}
	if len(SearchTerms(q.Text)) == 0 && q.Channel == "" && q.From == "" && q.Before.IsZero() && q.After.IsZero() && len(q.Has) == 0 {
		return fmt.Errorf("%w: search for words, or filter with in:, from:, before:, after: or has:", ErrInvalid)
	}
	return nil
}

func SearchTerms(text string) []string {
	var out []string
	for _, f := range strings.Fields(text) {
		f = strings.Trim(f, `"'*()`)
		if strings.IndexFunc(f, func(r rune) bool {
			return r > 127 || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		}) >= 0 {
			out = append(out, f)
		}
	}
	return out
}

func ParseSearch(s string, now time.Time) (SearchQuery, error) {
	var q SearchQuery
	var words []string
	for _, f := range strings.Fields(s) {
		key, val, ok := strings.Cut(f, ":")
		var err error
		switch {
		case !ok || val == "":
			words = append(words, f)
		case key == "in":
			q.Channel = strings.TrimSuffix(strings.TrimPrefix(val, "#"), "/")
		case key == "from":
			q.From = strings.TrimPrefix(val, "@")
		case key == "has":
			if !slices.Contains(q.Has, val) {
				q.Has = append(q.Has, val)
			}
		case key == "before":
			q.Before, err = ParseDay(val, now)
		case key == "after":
			q.After, err = ParseDay(val, now)
		default:
			words = append(words, f)
		}
		if err != nil {
			return q, err
		}
	}
	q.Text = strings.Join(words, " ")
	return q, ValidSearch(q)
}

func ParseDay(s string, now time.Time) (time.Time, error) {
	day := now.Local()
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
	switch s {
	case "today":
		return midnight, nil
	case "yesterday":
		return midnight.AddDate(0, 0, -1), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		return t, nil
	}
	for _, layout := range scheduleLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	if d, _, err := ParseEvery(s); err == nil && strings.TrimLeft(s, "0123456789") != s {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("%w: date %q (want 2026-01-02, today, yesterday, 3d or 12h ago)", ErrInvalid, s)
}
