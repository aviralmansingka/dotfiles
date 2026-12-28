package bus

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	NoteRule     = "rule"
	NoteDecision = "decision"

	MaxNote = 500
)

type Note struct {
	ID          int64      `json:"id"`
	Owner       string     `json:"owner"`
	Project     string     `json:"project,omitempty"`
	Kind        string     `json:"kind"`
	Text        string     `json:"text"`
	Source      int64      `json:"source,omitempty"`
	Author      string     `json:"author"`
	Replaces    int64      `json:"replaces,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	EndedBy     string     `json:"ended_by,omitempty"`
	EndedSource int64      `json:"ended_source,omitempty"`
}

type NoteInput struct {
	Actor    string `json:"actor"`
	Project  string `json:"project,omitempty"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	Source   int64  `json:"source,omitempty"`
	Replaces int64  `json:"replaces,omitempty"`
}

type ForgetInput struct {
	Actor   string `json:"actor"`
	Project string `json:"project,omitempty"`
	ID      int64  `json:"id"`
	Source  int64  `json:"source,omitempty"`
}

type NoteFilter struct {
	Owner string `json:"owner"`
	Ended bool   `json:"ended,omitempty"`
}

type Memory interface {
	Remember(ctx context.Context, in NoteInput) (Note, error)
	Forget(ctx context.Context, in ForgetInput) (Note, error)
	Notes(ctx context.Context, f NoteFilter) ([]Note, error)
}

func (n Note) Everywhere() bool { return n.Project == "" }

func (n Note) Covers(project string) bool {
	return n.Everywhere() || strings.EqualFold(n.Project, project)
}

func (in NoteInput) Same(n Note) bool {
	return n.EndedAt == nil && n.Kind == in.Kind && n.Text == in.Text && strings.EqualFold(n.Project, in.Project)
}

var (
	secretShapes = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`),
		regexp.MustCompile(`\b(gh[pousr]_|github_pat_|glpat-|xox[a-z]-|xapp-|[sr]k_live_|lin_(api|oauth)_|hv[sb]\.|AGE-SECRET-KEY-|pypi-AgE)[A-Za-z0-9_.-]{8,}`),
		regexp.MustCompile(`\b(sk-|npm_)[A-Za-z0-9_-]*[0-9][A-Za-z0-9_-]{12,}`),
		regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`),
		regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35}`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/-]{16,}`),
		regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`),
	}
	namedSecret = regexp.MustCompile(`(?i)\b(?:password|passwd|passphrase|secret|token|api[ _-]?key)\s*(?:is|=|:)\s*(\S+)`)
	longRun     = regexp.MustCompile(`[A-Za-z0-9+_=-]{32,}`)
)

func count(s, set string) int {
	return strings.Count(strings.Map(func(r rune) rune {
		if strings.ContainsRune(set, r) {
			return '#'
		}
		return -1
	}, s), "#")
}

const (
	digits = "0123456789"
	upper  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

func looksSecret(text string) bool {
	for _, re := range secretShapes {
		if re.MatchString(text) {
			return true
		}
	}
	for _, m := range namedSecret.FindAllStringSubmatch(text, -1) {
		if len(m[1]) >= 6 && count(m[1], digits) > 0 {
			return true
		}
	}
	return slices.ContainsFunc(longRun.FindAllString(text, -1), func(s string) bool {
		return count(s, digits) >= 3 && count(s, upper) >= 3 && strings.ToUpper(s) != s
	})
}

func (in NoteInput) Clean() (NoteInput, error) {
	in.Project = strings.TrimSpace(in.Project)
	in.Text = strings.Join(strings.Fields(strings.ToValidUTF8(strings.ReplaceAll(in.Text, "\x00", ""), "\uFFFD")), " ")
	switch n := utf8.RuneCountInString(in.Text); {
	case in.Kind != NoteRule && in.Kind != NoteDecision:
		return in, fmt.Errorf("%w: a note is a %s or a %s, not %q", ErrInvalid, NoteRule, NoteDecision, in.Kind)
	case n == 0:
		return in, fmt.Errorf("%w: the note is empty", ErrInvalid)
	case n > MaxNote:
		return in, fmt.Errorf("%w: the note has %d characters; the limit is %d", ErrInvalid, n, MaxNote)
	case looksSecret(in.Text):
		return in, fmt.Errorf("%w: the note looks like it holds a password, token or key; those never go in memory", ErrInvalid)
	}
	return in, nil
}

func userOf(actor string) string {
	user, _, _ := strings.Cut(actor, "/")
	return user
}

func NoteOwner(actor string, source int64) (string, error) {
	if err := ValidActor(actor); err != nil {
		return "", err
	}
	if !IsAgent(actor) {
		return actor, nil
	}
	if !IsCommander(actor) {
		return "", fmt.Errorf("%w: %s may only list notes; the commander keeps them", ErrForbidden, actor)
	}
	if source <= 0 {
		return "", fmt.Errorf("%w: %s needs the message that asked for this: --source MESSAGE", ErrForbidden, actor)
	}
	return userOf(actor), nil
}

func CheckNoteSource(m Message, actor string) error {
	owner := userOf(actor)
	switch {
	case m.ID == 0 || m.DeletedAt != nil:
		return fmt.Errorf("%w: the source message is missing or deleted", ErrForbidden)
	case m.Author != owner:
		return fmt.Errorf("%w: message #%d is from %s; only %s's own words make a note", ErrForbidden, m.ID, m.Author, owner)
	case !IsAgent(actor):
		return nil
	}
	if commander, ok := ConversationWith(m.Channel, m.Re, m.Author); ok && commander == actor || slices.Contains(m.Mentions, actor) {
		return nil
	}
	return fmt.Errorf("%w: message #%d was not sent to %s", ErrForbidden, m.ID, actor)
}

func (n Note) Endable(owner, project string) error {
	if n.Owner != owner || n.EndedAt != nil || project != "" && !n.Covers(project) {
		return fmt.Errorf("%w: no current note %d here", ErrNotFound, n.ID)
	}
	return nil
}

func (n Note) Replaceable(owner string, in NoteInput) error {
	if err := n.Endable(owner, in.Project); err != nil {
		return err
	}
	if !strings.EqualFold(n.Project, in.Project) {
		return fmt.Errorf("%w: note %d covers %s, not %s; remove it and add a new one to change what it covers", ErrInvalid, n.ID, scopeName(n.Project), scopeName(in.Project))
	}
	return nil
}

func scopeName(project string) string {
	if project == "" {
		return "every project"
	}
	return project
}
