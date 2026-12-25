package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/usage"
)

const promptWidth = 120

func Read(harness, path string) ([]usage.Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Parse(harness, f)
}

func Parse(harness string, r io.Reader) ([]usage.Turn, error) {
	var p parser
	switch harness {
	case "pi":
		p = &pi{}
	case "claude":
		p = &claude{}
	case "codex":
		p = &codex{}
	case "agy":
		return nil, nil
	default:
		return nil, fmt.Errorf("no usage parser for harness %q", harness)
	}
	b := &builder{harness: harness}
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] == '{' {
			p.line(b, line)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return b.finish(p), nil
}

type parser interface {
	line(b *builder, raw []byte)
	close(b *builder)
}

type builder struct {
	harness, session, model string
	turns                   []usage.Turn
	cur                     *usage.Turn
}

func (b *builder) begin(at time.Time, prompt string) {
	b.end()
	b.cur = &usage.Turn{Harness: b.harness, Seq: len(b.turns), Started: at, Ended: at, Prompt: firstLine(prompt), Model: b.model}
}

func (b *builder) turn(at time.Time) *usage.Turn {
	if b.cur == nil {
		b.begin(at, "")
	}
	return b.cur
}

func (b *builder) seen(at time.Time) {
	if b.cur == nil || at.IsZero() {
		return
	}
	if b.cur.Started.IsZero() {
		b.cur.Started = at
	}
	if at.After(b.cur.Ended) {
		b.cur.Ended = at
	}
}

func (b *builder) end() {
	if b.cur != nil {
		b.turns = append(b.turns, *b.cur)
		b.cur = nil
	}
}

func (b *builder) finish(p parser) []usage.Turn {
	p.close(b)
	b.end()
	out := make([]usage.Turn, 0, len(b.turns))
	for _, t := range b.turns {
		t.Session = b.session
		t.Key = usage.Key(t.Harness, t.Session, t.Seq)
		if t.Ended.Before(t.Started) {
			t.Ended = t.Started
		}
		out = append(out, t)
	}
	return out
}

func stamp(v string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > promptWidth {
		s = string(r[:promptWidth-1]) + "…"
	}
	return s
}

func textOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				return b.Text
			}
		}
	}
	return ""
}
