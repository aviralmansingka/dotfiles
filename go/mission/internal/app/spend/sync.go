package spend

import (
	"context"
	"errors"

	"mission.local/prototype/internal/domain/mission"
)

type Transcripts func(harness, cwd, session string) string

type Synced struct {
	Attempts int `json:"attempts"`
	Turns    int `json:"turns"`
	Missing  int `json:"missing"`
}

func (c Collector) SyncAttempts(ctx context.Context, records []mission.Record, files Transcripts) (Synced, error) {
	var out Synced
	for _, r := range records {
		for _, a := range r.State.Attempts {
			if a.Harness == "" || a.SessionID == "" && a.SessionFile == "" {
				continue
			}
			file := a.SessionFile
			if file == "" && files != nil {
				file = files(a.Harness, a.Cwd, a.SessionID)
			}
			turns, err := c.Collect(ctx, Source{
				Actor: a.Agent, Harness: a.Harness, Session: a.SessionID, Machine: a.Machine,
				Mission: r.Handle, Step: a.Step, Attempt: a.ID, File: file,
				Open: a.Status == mission.AttemptRunning && !a.ProcessExited,
			})
			if errors.Is(err, ErrNoTranscript) {
				out.Missing++
				continue
			}
			if err != nil {
				return out, err
			}
			out.Attempts++
			out.Turns += len(turns)
		}
	}
	return out, nil
}
