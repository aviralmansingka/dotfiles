package review

import (
	"fmt"
	"slices"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/git"
)

type Evidence interface {
	Verified(mission.Record, mission.Attempt) bool
	Merge(mission.Record, mission.Attempt) (retire func() error, err error)
	Refresh(handle, checkpoint string) (moved bool, err error)
}

type Shipper interface {
	Lands(mission.Record) bool
	Shipped(mission.Record) mission.Record
}

type Review struct {
	Ledger   *ledger.Ledger
	Evidence Evidence
	Files    artifacts.Files
	Identity git.Identity
	Shipper  Shipper
}

type DecisionView struct {
	ledger.RecordView
	AlreadyDecided bool `json:"already_decided,omitempty"`
}

type Request struct {
	Handle   string
	ID       string
	Decision mission.Ruling
	Note     string
	Actor    string
	Revision int
	Order    *mission.Order
}

type Outcome struct {
	Record  mission.Record
	Already bool
}

func requirementMessage(h, id string, missing []string) string {
	return fmt.Sprintf("decision needs %s; --actor defaults to git user.name. Run:\n  %s",
		strings.Join(missing, " and "), mission.AcceptCommand(h, id, ""))
}

func (s *Review) Accept(h, id, note, actor string) (any, error) {
	out, e := s.Decide(Request{Handle: h, ID: id, Decision: mission.RulingAccept, Note: note, Actor: actor})
	if e != nil {
		return nil, e
	}
	return DecisionView{RecordView: ledger.View(out.Record), AlreadyDecided: out.Already}, nil
}

const mergeTries = 5

func (s *Review) Decide(req Request) (Outcome, error) {
	if req.Decision != mission.RulingAccept && req.Decision != mission.RulingRevise {
		return Outcome{}, mission.Problem("invalid_decision", "decision must be accept or revise")
	}
	out, e := s.decide(req)
	for range mergeTries {
		if de, ok := e.(*mission.DomainError); !ok || de.Code != "mission_tip_changed" {
			break
		}
		moved, refreshed := s.Evidence.Refresh(req.Handle, req.ID)
		if refreshed != nil {
			return out, refreshed
		}
		if !moved {
			break
		}
		req.Revision = 0
		out, e = s.decide(req)
	}
	return out, e
}

func (s *Review) decide(req Request) (Outcome, error) {
	var out Outcome
	var retire func() error
	rec, e := s.Ledger.Update(req.Handle, func(r *mission.Record) error {
		id, e := ledger.ReviewTarget(*r, req.ID)
		if e != nil {
			id = req.ID
			if id == "" {
				id = r.State.Pending
			}
			actor := strings.TrimSpace(req.Actor)
			if actor == "" {
				actor = ledger.DefaultActor(s.Identity)
			}
			if id != "" && r.State.Decided(id, req.Decision, actor, strings.TrimSpace(req.Note)) {
				out = Outcome{Already: true}
				return mission.ErrNoWrite
			}
			return e
		}
		if e := r.RequireOpen(); e != nil {
			return e
		}
		if e := r.State.Carry(req.Order); e != nil {
			return e
		}
		note, actor := strings.TrimSpace(req.Note), strings.TrimSpace(req.Actor)
		if actor == "" {
			actor = ledger.DefaultActor(s.Identity)
		}
		var missing []string
		if note == "" {
			missing = append(missing, "--note TEXT")
		}
		if actor == "" {
			missing = append(missing, "--actor NAME")
		}
		if len(missing) > 0 {
			code := "actor_required"
			if note == "" {
				code = "note_required"
			}
			return mission.Problem(code, "%s", requirementMessage(req.Handle, id, missing))
		}
		cs := r.State.Checkpoints[id]
		if cs.Status != mission.CheckpointPending {
			if r.State.Decided(id, req.Decision, actor, note) {
				out = Outcome{Already: true}
				return mission.ErrNoWrite
			}
			return mission.Problem("review_not_pending", "review %s is no longer pending; inspect the mission with:\n  mission steps %s", id, r.Handle)
		}
		if req.Revision > 0 && r.State.Revision != req.Revision {
			return mission.Problem("revision_conflict", "expected revision %d, current %d", req.Revision, r.State.Revision)
		}
		if r.DefinitionHash != r.State.SpecHash {
			return mission.Problem("brief_changed", "the mission brief changed after the review opened; inspect it with:\n  mission steps %s", r.Handle)
		}
		p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, cs.Evidence)
		if e != nil {
			return e
		}
		b, e := ledger.BoundedFile(p, 16<<20)
		if e != nil || mission.Digest(b) != cs.Hash {
			return mission.Problem("evidence_changed", "the reviewed evidence changed; run checks again before:\n  mission accept %s %s --note \"Reviewed the new evidence\"", r.Handle, id)
		}
		if req.Decision == mission.RulingAccept {
			a, e := mission.FindAttempt(&r.State, cs.Attempt)
			if e != nil || len(a.Verifications) == 0 {
				return mission.Problem("evidence_changed", "checkpoint %s has no checked attempt; acceptance requires checked evidence", id)
			}
			if a.SpecHash != r.State.SpecHash {
				return mission.Problem("brief_changed", "the mission brief changed since the checkpoint's checks ran")
			}
			last := a.Verifications[len(a.Verifications)-1]
			if cs.Evidence != a.Artifact || retire == nil && !s.Evidence.Verified(*r, *a) || !slices.Contains(last.Results[0].Evidence, mission.Evidence{Path: cs.Evidence, Hash: cs.Hash}) {
				return mission.Problem("evidence_changed", "checked input or verification evidence changed since this result; run checks again before:\n  mission accept %s %s --note \"Reviewed the new evidence\"", r.Handle, id)
			}
			if retire == nil {
				merged, e := s.Evidence.Merge(*r, *a)
				if e != nil {
					return e
				}
				retire = merged
			}
		}
		r.Lands = s.Shipper != nil && s.Shipper.Lands(*r)
		return r.Decide(id, req.Decision, actor, note)
	})
	if e != nil {
		return out, e
	}
	if retire != nil {
		if e := retire(); e != nil {
			return out, e
		}
	}
	if s.Shipper != nil {
		rec = s.Shipper.Shipped(rec)
	}
	out.Record = rec
	return out, nil
}
