package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/adapters/github"
	"mission.local/prototype/internal/adapters/linear"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/settle"
	"mission.local/prototype/internal/app/trackersync"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/grant"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/pulls"
)

func tracked(repo mission.Repo) bool { return repo.Tracker == "github" || repo.Tracker == "linear" }

func specsFor(repo mission.Repo) (missions.Specs, error) {
	switch repo.Tracker {
	case "github":
		gh, err := githubIssuer()
		if err != nil {
			return nil, err
		}
		s := &github.Specs{Repo: repo.GitHubRepo, BaseURL: os.Getenv("MISSION_GITHUB_API_URL"), Owner: os.Getenv("MISSION_GITHUB_OWNER")}
		if gh != nil {
			s.Token = func(ctx context.Context) (string, error) {
				g, err := gh.Issue(ctx, grant.Request{Actor: "mission-sync", Repos: []string{repo.GitHubRepo},
					Permissions: map[string]string{"issues": "write", "metadata": "read", "pull_requests": "read"}, Until: time.Now().Add(30 * time.Minute)})
				return g.Env["GITHUB_TOKEN"], err
			}
		}
		return s, nil
	case "linear":
		return &linear.Specs{Team: repo.LinearTeam, BaseURL: os.Getenv("MISSION_LINEAR_API_URL"), Owner: os.Getenv("MISSION_LINEAR_OWNER"),
			ProjectID: repo.LinearProject, States: repo.LinearStates, Key: linearKey}, nil
	}
	return nil, nil
}

func linearKey(ctx context.Context) (string, error) {
	if k := strings.TrimSpace(os.Getenv("LINEAR_API_KEY")); k != "" {
		return k, nil
	}
	v, done, err := linearVault(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	lin, err := linearIssuer(v)
	if err != nil || lin == nil {
		return "", cmp.Or(err, fmt.Errorf("linear: set LINEAR_API_KEY or the Linear OAuth app (mission linear login): %w", missions.ErrNoLogin))
	}
	g, err := lin.Issue(ctx, grant.Request{Actor: "mission-sync", Until: time.Now().Add(30 * time.Minute)})
	return g.Env["LINEAR_API_KEY"], err
}

type commands struct{ s *app }

func (c commands) Adopt(m mission.Mission, t mission.Ticket, closed []string, event mission.PendingSync) error {
	if err := mission.Validate(m); err != nil {
		return err
	}
	_, err := c.s.Store.CreateQueued(m, []mission.PendingSync{event}, func(st *mission.State) { st.Adopt(t, closed) })
	return err
}

func (c commands) PassClosed(h string, closed []string) error {
	return c.s.sorties().PassClosed(h, closed)
}

func (c commands) Complete(h, note string) error {
	_, err := c.s.sorties().Succeed(h, note)
	return err
}

func (c commands) Redefine(h string, next mission.Mission, revision int) error {
	_, err := c.s.definer().EditMission(h, next, revision, false)
	return err
}

func (c commands) Decide(h, checkpoint string, ruling mission.Ruling, note, actor string) error {
	_, err := c.s.review().Decide(review.Request{Handle: h, ID: checkpoint, Decision: ruling, Note: note, Actor: actor})
	return err
}

func (c commands) Cancel(h, note string) error {
	_, err := c.s.sorties().Cancel(h, note)
	return err
}

func trackerActors() map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(os.Getenv("MISSION_TRACKER_ACTORS"), ",") {
		login, actor, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && login != "" && actor != "" {
			out[strings.ToLower(login)] = actor
		}
	}
	return out
}

func (s *app) tracker() *trackersync.Sync {
	actors := trackerActors()
	return &trackersync.Sync{Missions: s.Store.Runtime, Outbox: s.Store.Queue, Repos: s.Store.Registry, Specs: specsFor,
		Commands: commands{s}, Closer: commands{s}, Owner: os.Getenv("MISSION_TRACKER_OWNER_ACTOR"), Blobs: s.Store.Blobs,
		Actor:  func(_, login string) string { return actors[strings.ToLower(login)] },
		Report: func(err error) { fmt.Fprintln(os.Stderr, "mission tracker:", err) }}
}

func (s *app) push(h string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.tracker().Push(ctx, h)
}

const (
	trackerSystem  = "mission-tracker"
	trackerCursor  = "pulled_at"
	trackerTried   = "tried_at"
	trackerLinks   = "links"
	refreshEvery   = time.Minute
	refreshLate    = 2 * time.Minute
	refreshPatient = 10 * time.Second
)

func cmdTracker(a Args, s *app) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if a.At(1) == "keep" && len(a.Pos) == 4 {
		if err := s.tracker().Keep(ctx, a.At(2), a.At(3)); err != nil {
			return nil, err
		}
		r, err := s.ledger().Load(a.At(2))
		if err != nil {
			return nil, err
		}
		return ledger.View(r), nil
	}
	if a.At(1) != "sync" {
		return nil, mission.Problem("usage", "use mission tracker sync, or mission tracker keep REPO/SLUG mission|tracker")
	}
	b, err := openBus(ctx)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	return s.refresh(ctx, b, true)
}

type trackerPass struct {
	Pushed int       `json:"pushed"`
	Since  time.Time `json:"since"`
	Next   time.Time `json:"next"`
}

func cursorTime(ctx context.Context, b bus.Links, name string) (time.Time, error) {
	raw, err := b.SyncCursor(ctx, trackerSystem, name)
	if errors.Is(err, bus.ErrNotFound) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	t, _ := time.Parse(time.RFC3339Nano, raw)
	return t, nil
}

func (s *app) refresh(ctx context.Context, b bus.Links, full bool) (trackerPass, error) {
	out := trackerPass{Next: time.Now().UTC()}
	if err := b.SetSyncCursor(ctx, trackerSystem, trackerTried, out.Next.Format(time.RFC3339Nano)); err != nil {
		return out, err
	}
	errs := []error{s.syncTrackers(ctx, b, full, &out), s.settle(ctx)}
	return out, errors.Join(errs...)
}

func (s *app) syncTrackers(ctx context.Context, b bus.Links, full bool, out *trackerPass) error {
	sync := s.tracker()
	var errs []error
	for {
		n, err := sync.Drain(ctx, 20)
		out.Pushed += n
		errs = append(errs, err)
		if n < 20 || err != nil {
			break
		}
	}
	pulled, err := cursorTime(ctx, b, trackerCursor)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	links, linked, err := s.trackerLinks(ctx, b)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	full = full || links != linked
	out.Since = pulled.Add(-time.Minute)
	if pulled.IsZero() {
		out.Since, full = out.Next.Add(-24*time.Hour), true
	}
	if err := sync.Pull(ctx, out.Since, full); err != nil {
		return errors.Join(append(errs, err)...)
	}
	errs = append(errs, b.SetSyncCursor(ctx, trackerSystem, trackerCursor, out.Next.Format(time.RFC3339Nano)))
	if links != linked {
		errs = append(errs, b.SetSyncCursor(ctx, trackerSystem, trackerLinks, links))
	}
	return errors.Join(errs...)
}

func (s *app) settle(ctx context.Context) error {
	return (&settle.Settler{Ledger: s.ledger(), Reads: s.pullsReader()}).Pass(ctx)
}

func (s *app) pullsReader() pulls.Reader {
	if s.Pulls != nil {
		return s.Pulls
	}
	r := github.Reads{BaseURL: os.Getenv("MISSION_GITHUB_API_URL")}
	if gh, err := githubIssuer(); err == nil && gh != nil {
		reading := func(names ...string) func(context.Context, string) (string, error) {
			permissions := map[string]string{}
			for _, name := range names {
				permissions[name] = "read"
			}
			return func(ctx context.Context, repo string) (string, error) {
				g, err := gh.Issue(ctx, grant.Request{Actor: "mission-sync", Repos: []string{repo}, Permissions: permissions, Until: time.Now().Add(30 * time.Minute)})
				return g.Env["GITHUB_TOKEN"], err
			}
		}
		checks := reading("metadata", "checks", "statuses")
		r.Token = reading("issues", "metadata", "pull_requests")
		r.Checks = func(ctx context.Context, repo string) (string, error) {
			if key, err := checks(ctx, repo); err == nil {
				return key, nil
			}
			return r.Token(ctx, repo)
		}
	}
	return r
}

func (s *app) trackerLinks(ctx context.Context, b bus.Links) (links, linked string, err error) {
	repos, err := s.Store.Registry.MissionRepos(ctx)
	if err != nil {
		return "", "", err
	}
	var parts []string
	for _, r := range repos {
		if tracked(r) {
			parts = append(parts, strings.Join([]string{r.Slug, r.Tracker, r.GitHubRepo, r.LinearTeam, r.LinearProject}, " "))
		}
	}
	slices.Sort(parts)
	linked, err = b.SyncCursor(ctx, trackerSystem, trackerLinks)
	if errors.Is(err, bus.ErrNotFound) {
		err = nil
	}
	return strings.Join(parts, "\n"), linked, err
}

func (s *app) refreshIfOlder(ctx context.Context, b bus.Links, age time.Duration) error {
	repos, err := s.Store.Registry.MissionRepos(ctx)
	if err != nil {
		return err
	}
	due := slices.ContainsFunc(repos, tracked)
	if !due {
		records, e := s.ledger().List()
		if e != nil {
			return e
		}
		due = slices.ContainsFunc(records, func(r mission.Record) bool { return r.State.Status == mission.StatusParked || r.AwaitsMerge() })
	}
	if !due {
		return nil
	}
	tried, err := cursorTime(ctx, b, trackerTried)
	if err != nil || time.Since(tried) < age {
		return err
	}
	_, err = s.refresh(ctx, b, false)
	return err
}

func refreshesItself(b any) bool {
	r, ok := b.(interface{ ServerSendsDue() bool })
	return ok && r.ServerSendsDue()
}

func reportRefresh(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "mission tracker:", err)
	}
}

func (s *app) freshen() {
	b, err := openBus(context.Background())
	if err != nil {
		return
	}
	defer b.Close()
	if refreshesItself(b) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), refreshPatient)
	defer cancel()
	if err := s.refreshIfOlder(ctx, b, refreshLate); err != nil {
		fmt.Fprintln(os.Stderr, "mission tracker:", err)
	}
}

func followTrackers(ctx context.Context, state string, b missionBus, poll time.Duration, server bool, report func(context.Context, error)) {
	if refreshesItself(b) {
		return
	}
	st, err := storeOn(state, b)
	if err != nil {
		report(ctx, err)
		return
	}
	s := newApp(st, "mission tracker")
	s.Beats, s.Bus = storeBeats{b}, func() (bus.Store, error) { return keptOpen{b}, nil }
	age := refreshLate
	if server {
		age = refreshEvery
		if repos, err := st.Registry.MissionRepos(ctx); err == nil && slices.ContainsFunc(repos, tracked) {
			_, err := s.refresh(ctx, b, true)
			report(ctx, err)
		}
	} else {
		report(ctx, s.refreshIfOlder(ctx, b, age))
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			report(ctx, s.refreshIfOlder(ctx, b, age))
		}
	}
}

type keptOpen struct{ bus.Store }

func (keptOpen) Close() error { return nil }
