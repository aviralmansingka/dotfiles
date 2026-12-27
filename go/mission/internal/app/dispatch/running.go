package dispatch

import (
	"context"

	"mission.local/prototype/internal/ports/bus"
)

type openDispatch interface {
	OpenDispatch(ctx context.Context) ([]bus.DispatchJob, error)
}

func Running(ctx context.Context, q openDispatch) ([]bus.DispatchJob, error) {
	open, err := q.OpenDispatch(ctx)
	if err != nil {
		return nil, err
	}
	var out []bus.DispatchJob
	for _, j := range open {
		if j.State == "running" && !j.Ready {
			out = append(out, j)
		}
	}
	return out, nil
}
