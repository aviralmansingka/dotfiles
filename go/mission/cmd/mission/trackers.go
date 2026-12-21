package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"mission.local/prototype/internal/adapters/github"
	"mission.local/prototype/internal/adapters/linear"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/trackersync"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/grant"
	"mission.local/prototype/internal/ports/missions"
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
					Permissions: map[string]string{"issues": "write", "metadata": "read"}, Until: time.Now().Add(30 * time.Minute)})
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
		return "", errors.Join(err, errors.New("linear: set LINEAR_API_KEY or the Linear OAuth app (mission linear login)"))
	}
	g, err := lin.Issue(ctx, grant.Request{Actor: "mission-sync", Until: time.Now().Add(30 * time.Minute)})
	return g.Env["LINEAR_API_KEY"], err
}

type commands struct{ s *app }

func (c commands) Redefine(h string, next mission.Mission) error {
	_, err := c.s.definer().EditMission(h, next, 0, false)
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
		Commands: commands{s}, Owner: os.Getenv("MISSION_TRACKER_OWNER_ACTOR"), Blobs: s.Store.Blobs,
		Actor:  func(_, login string) string { return actors[strings.ToLower(login)] },
		Report: func(err error) { fmt.Fprintln(os.Stderr, "mission tracker:", err) }}
}

func (s *app) push(h string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.tracker().Push(ctx, h)
}

const trackerCursor = "pulled_at"

func cmdTracker(a Args, s *app) (any, error) {
	if a.At(1) != "sync" {
		return nil, mission.Problem("usage", "use mission tracker sync [--once]")
	}
	interval := time.Minute
	for {
		out, err := s.trackerPass()
		if a.Has("once") {
			return out, err
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "mission tracker:", err)
		}
		time.Sleep(interval)
	}
}

type trackerPass struct {
	Pushed int       `json:"pushed"`
	Since  time.Time `json:"since"`
	Next   time.Time `json:"next"`
}

func (s *app) trackerPass() (trackerPass, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var out trackerPass
	b, err := openBus(ctx)
	if err != nil {
		return out, err
	}
	defer b.Close()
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
	raw, err := b.SyncCursor(ctx, "mission-tracker", trackerCursor)
	if errors.Is(err, bus.ErrNotFound) {
		raw, err = "", nil
	}
	if err != nil {
		return out, errors.Join(append(errs, err)...)
	}
	out.Next = time.Now().UTC()
	out.Since = out.Next.Add(-24 * time.Hour)
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		out.Since = t.Add(-time.Minute)
	}
	if err := sync.Pull(ctx, out.Since); err != nil {
		return out, errors.Join(append(errs, err)...)
	}
	errs = append(errs, b.SetSyncCursor(ctx, "mission-tracker", trackerCursor, out.Next.Format(time.RFC3339Nano)))
	return out, errors.Join(errs...)
}
