package claims

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
)

type Reports struct {
	Ledger *ledger.Ledger
	Files  artifacts.Files
}

type JudgeRef = mission.JudgeRef

func isJudge(actor string) bool { return strings.HasPrefix(strings.ToLower(actor), "judge") }

func (s *Reports) Progress(h, id, actor string, p mission.Progress, paths []string, judges ...JudgeRef) (mission.Record, error) {
	actor = strings.TrimSpace(actor)
	if e := mission.CheckProgress(p, len(paths), actor); e != nil {
		return mission.Record{}, e
	}
	var judge *JudgeRef
	if isJudge(actor) {
		j := JudgeRef{}
		if len(judges) > 0 {
			j = judges[0]
		}
		j.ID, j.File = strings.TrimSpace(j.ID), strings.TrimSpace(j.File)
		if j.ID == "" {
			return mission.Record{}, mission.Problem("usage", "a judge progress needs --session-id naming the judge session")
		}
		if len(j.ID) > 256 || len(j.File) > 4096 {
			return mission.Record{}, mission.Problem("usage", "judge session id or file is too long")
		}
		judge = &j
	}
	request, _ := json.Marshal(struct {
		P     mission.Progress
		Paths []string
		Actor string    `json:",omitempty"`
		Judge *JudgeRef `json:",omitempty"`
	}{p, paths, actor, judge})
	finger := mission.Digest(request)
	return s.Ledger.Update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if seen, e := a.ProgressSeen(p.ID, finger); seen {
			return e
		}
		if _, e := r.State.HeldRun(id); e != nil {
			return e
		}
		if e := a.RoomForProgress(judge != nil); e != nil {
			return e
		}
		for _, path := range paths {
			prefix := fmt.Sprintf("artifacts/%03d/", a.Sequence)
			if !strings.HasPrefix(path, prefix) || filepath.ToSlash(filepath.Clean(path)) != path {
				return mission.Problem("invalid_evidence", "evidence must be relative to this attempt: %s", prefix)
			}
			full, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, path)
			if e != nil {
				return e
			}
			b, e := readBounded(full, 16<<20)
			if e != nil {
				return e
			}
			p.Evidence = append(p.Evidence, mission.Evidence{Path: path, Hash: mission.Digest(b)})
		}
		p.Fingerprint = finger
		r.State.RecordProgress(a, p, actor, judge)
		return nil
	})
}

func (s *Reports) Hook(h, id string, ev mission.Event) (mission.Record, error) {
	if e := mission.CheckHook(ev); e != nil {
		return mission.Record{}, e
	}
	if ev.ID == "" {
		ev.ID = mission.UID("event-")
	}
	ev.At = ""
	ev.Fingerprint = ""
	b, _ := json.Marshal(ev)
	finger := mission.Digest(b)
	return s.Ledger.Update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if a.TakenOverBy != "" {
			_, e = r.State.HeldRun(id)
			return e
		}
		recorded, e := r.State.RecordHook(a, ev, finger)
		if e != nil || !recorded || !ev.Settles() {
			return e
		}
		return s.SnapshotTranscript(r, a)
	})
}

func (s *Reports) SnapshotTranscript(r *mission.Record, a *mission.Attempt) error {
	if a.SessionFile == "" {
		return nil
	}
	f, e := os.Open(a.SessionFile)
	if e != nil {
		return mission.Problem("transcript_unavailable", "cannot preserve session transcript: %v", e)
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if e != nil {
		return e
	}
	if len(b) > 16<<20 {
		return mission.Problem("transcript_too_large", "transcript exceeds prototype's 16 MiB preservation limit")
	}
	rel := filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", a.Sequence), "session.jsonl"))
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, rel)
	if e != nil {
		return e
	}
	if e = s.Files.Write(p, b); e != nil {
		return e
	}
	a.TranscriptSaved(rel)
	return nil
}

func readBounded(path string, max int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > max {
		return nil, mission.Problem("too_large", "evidence exceeds size limit")
	}
	return b, nil
}
