package spend

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type Transcripts func(harness, cwd, session string) string

type Synced struct {
	Sessions int `json:"sessions"`
	Turns    int `json:"turns"`
	Missing  int `json:"missing"`
}

func CrewSources(records []mission.Record, user string, files Transcripts) []Source {
	actor := func(name string) string {
		if user == "" || strings.Contains(name, "/") {
			return name
		}
		return user + "/" + name
	}
	var out []Source
	for _, r := range records {
		for _, so := range r.State.Sorties {
			if so.Session != "" {
				out = append(out, Source{Actor: actor(ledger.CaptainName(r)), Harness: "pi", Session: so.Session, Machine: so.Machine,
					Mission: r.Handle, File: files("pi", "", so.Session)})
			}
		}
		for _, a := range r.State.Attempts {
			if a.Harness == "" || a.SessionID == "" && a.SessionFile == "" {
				continue
			}
			out = append(out, Source{
				Actor: actor(a.Agent), Harness: a.Harness, Session: a.SessionID, Machine: a.Machine,
				Mission: r.Handle, Step: a.Step, Attempt: a.ID, File: cmp.Or(a.SessionFile, files(a.Harness, a.Cwd, a.SessionID)),
				Open: a.Status == mission.AttemptRunning && !a.ProcessExited,
			})
		}
	}
	return out
}

func (c Collector) Sync(ctx context.Context, sources []Source) (Synced, error) {
	return c.sync(ctx, sources, map[string]reading{})
}

type reading struct {
	size int64
	mod  time.Time
	open bool
}

func (c Collector) sync(ctx context.Context, sources []Source, seen map[string]reading) (Synced, error) {
	var out Synced
	var errs []error
	for _, src := range sources {
		src.File = newest(src.File)
		now := reading{open: src.Open}
		if st, err := os.Stat(src.File); err == nil {
			now.size, now.mod = st.Size(), st.ModTime()
		}
		key := src.Mission + "/" + src.Attempt + "/" + src.File
		if was, ok := seen[key]; ok && was == now {
			continue
		}
		turns, err := c.Collect(ctx, src)
		if errors.Is(err, ErrNoTranscript) {
			out.Missing++
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("usage of %s: %w", src.Actor, err))
			continue
		}
		seen[key] = now
		out.Sessions++
		out.Turns += len(turns)
	}
	return out, errors.Join(errs...)
}

func (c Collector) Follow(ctx context.Context, list func() ([]Source, error), every time.Duration, report func(error)) {
	seen, last := map[string]reading{}, ""
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		sources, err := list()
		if err == nil {
			_, err = c.sync(ctx, sources, seen)
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			last = ""
		} else if err.Error() != last {
			last = err.Error()
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
