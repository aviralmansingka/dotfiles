package missions

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type JudgeRef = mission.JudgeRef

func isJudge(actor string) bool { return strings.HasPrefix(strings.ToLower(actor), "judge") }

func (s *App) Progress(h, id, actor string, p mission.Progress, paths []string, judges ...JudgeRef) (mission.Record, error) {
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
	return s.Update(h, func(r *mission.Record) error {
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
