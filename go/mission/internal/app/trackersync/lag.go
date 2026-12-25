package trackersync

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
)

const drainsWithin = 2 * time.Minute

type Lag struct {
	Handle string    `json:"handle"`
	Target string    `json:"target"`
	Writes int       `json:"writes"`
	Next   time.Time `json:"next"`
	Error  string    `json:"error,omitempty"`
}

func Behind(ctx context.Context, outbox missions.Outbox, repos missions.Repos, now time.Time) ([]Lag, error) {
	q, err := outbox.Outbox(ctx, "")
	if err != nil || len(q) == 0 {
		return nil, err
	}
	known, err := repos.MissionRepos(ctx)
	if err != nil {
		return nil, err
	}
	targets := map[string]string{}
	for _, r := range known {
		targets[r.Slug] = Target(r)
	}
	var out []Lag
	stuck := map[string]bool{}
	for _, o := range q {
		i := slices.IndexFunc(out, func(l Lag) bool { return l.Handle == o.Handle })
		if i < 0 {
			repo, _, _ := strings.Cut(o.Handle, "/")
			out, i = append(out, Lag{Handle: o.Handle, Target: targets[repo], Next: o.NextAt}), len(out)
		}
		out[i].Writes++
		out[i].Error = cmp.Or(out[i].Error, o.Error)
		stuck[o.Handle] = stuck[o.Handle] || o.Error != "" || now.Sub(o.NextAt) > drainsWithin
	}
	return slices.DeleteFunc(out, func(l Lag) bool { return !stuck[l.Handle] }), nil
}

func Target(r mission.Repo) string {
	switch r.Tracker {
	case "github":
		return "GitHub " + r.GitHubRepo
	case "linear":
		return "Linear " + r.LinearTeam
	}
	return r.Slug
}

func Writes(n int) string {
	if n == 1 {
		return "1 write"
	}
	return fmt.Sprintf("%d writes", n)
}
