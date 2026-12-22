package spend

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/ports/usage"
)

type Source struct {
	Actor   string
	Harness string
	Session string
	Machine string
	Thread  int64
	Mission string
	Step    string
	Attempt string
	File    string
	Open    bool
}

var ErrNoTranscript = errors.New("no transcript")

type Parse func(harness string, r io.Reader) ([]usage.Turn, error)

type Collector struct {
	Store usage.Store
	Parse Parse
}

func (c Collector) Collect(ctx context.Context, src Source) ([]usage.Turn, error) {
	turns, err := c.read(src)
	if err != nil {
		return nil, err
	}
	if src, err = c.attributed(ctx, src, turns); err != nil {
		return nil, err
	}
	for i := range turns {
		t := &turns[i]
		t.Actor, t.Machine, t.Thread = src.Actor, src.Machine, src.Thread
		t.Mission, t.Step, t.Attempt = src.Mission, src.Step, src.Attempt
		if t.Session == "" {
			t.Session = src.Session
			t.Key = usage.Key(t.Harness, t.Session, t.Seq)
		}
	}
	if src.Open && len(turns) > 0 {
		turns[len(turns)-1].Open = true
	}
	for start := 0; start < len(turns); start += usage.MaxRecord {
		if err := c.Store.RecordUsage(ctx, turns[start:min(len(turns), start+usage.MaxRecord)]); err != nil {
			return nil, err
		}
	}
	return turns, nil
}

func (c Collector) attributed(ctx context.Context, src Source, turns []usage.Turn) (Source, error) {
	if src.Mission != "" || len(turns) == 0 {
		return src, nil
	}
	session := cmp.Or(turns[0].Session, src.Session)
	known, err := c.Store.Usage(ctx, usage.Filter{Actor: src.Actor, Since: turns[0].Started})
	if err != nil {
		return src, err
	}
	for _, t := range known {
		if t.Mission != "" && t.Harness == src.Harness && t.Session == session {
			src.Mission, src.Step, src.Attempt, src.Thread = t.Mission, t.Step, t.Attempt, t.Thread
		}
	}
	return src, nil
}

func newest(file string) string {
	if !strings.Contains(file, "*") {
		return file
	}
	if matches, _ := filepath.Glob(file); len(matches) > 0 {
		return matches[len(matches)-1]
	}
	return file
}

func (c Collector) read(src Source) ([]usage.Turn, error) {
	file := newest(src.File)
	if file == "" {
		return nil, fmt.Errorf("%w for %s session %s", ErrNoTranscript, src.Harness, src.Session)
	}
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNoTranscript, file)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return c.Parse(src.Harness, f)
}
