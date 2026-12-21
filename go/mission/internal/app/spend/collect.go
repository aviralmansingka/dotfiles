package spend

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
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
	Archive string
	Within  string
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

func (c Collector) read(src Source) ([]usage.Turn, error) {
	if src.Archive != "" {
		return c.fromArchive(src)
	}
	file := src.File
	if strings.Contains(file, "*") {
		matches, _ := filepath.Glob(file)
		if len(matches) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrNoTranscript, file)
		}
		file = matches[len(matches)-1]
	}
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

func (c Collector) fromArchive(src Source) ([]usage.Turn, error) {
	f, err := os.Open(src.Archive)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: %s in %s", ErrNoTranscript, src.Within, src.Archive)
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(path.Clean(h.Name), "./")
		if ok, _ := path.Match(src.Within, name); ok && h.Typeflag == tar.TypeReg {
			return c.Parse(src.Harness, tr)
		}
	}
}

func HomeRelative(file string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(home, file)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.ToSlash(rel)
}
