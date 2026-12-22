package spend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type Transcripts func(harness, cwd, session string) string

type Synced struct {
	Attempts int `json:"attempts"`
	Turns    int `json:"turns"`
	Missing  int `json:"missing"`
}

func (c Collector) SyncAttempts(ctx context.Context, records []mission.Record, files Transcripts) (Synced, error) {
	return c.syncAttempts(ctx, records, files, map[string]reading{})
}

type reading struct {
	file string
	size int64
	mod  time.Time
	open bool
}

func (c Collector) syncAttempts(ctx context.Context, records []mission.Record, files Transcripts, seen map[string]reading) (Synced, error) {
	var out Synced
	var errs []error
	for _, r := range records {
		for _, a := range r.State.Attempts {
			if a.Harness == "" || a.SessionID == "" && a.SessionFile == "" {
				continue
			}
			file := a.SessionFile
			if file == "" && files != nil {
				file = files(a.Harness, a.Cwd, a.SessionID)
			}
			now := reading{file: newest(file), open: a.Status == mission.AttemptRunning && !a.ProcessExited}
			if st, err := os.Stat(now.file); err == nil {
				now.size, now.mod = st.Size(), st.ModTime()
			}
			key := r.Handle + "/" + a.ID
			if seen[key] == now {
				continue
			}
			turns, err := c.Collect(ctx, Source{
				Actor: a.Agent, Harness: a.Harness, Session: a.SessionID, Machine: a.Machine,
				Mission: r.Handle, Step: a.Step, Attempt: a.ID, File: now.file, Open: now.open,
			})
			if errors.Is(err, ErrNoTranscript) {
				out.Missing++
				continue
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("usage of %s %s: %w", r.Handle, a.ID, err))
				continue
			}
			seen[key] = now
			out.Attempts++
			out.Turns += len(turns)
		}
	}
	return out, errors.Join(errs...)
}

func (c Collector) Follow(ctx context.Context, list func() ([]mission.Record, error), files Transcripts, every time.Duration, report func(error)) {
	seen, last := map[string]reading{}, ""
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		records, err := list()
		if err == nil {
			_, err = c.syncAttempts(ctx, records, files, seen)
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
