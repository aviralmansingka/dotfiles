package verify

import (
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func (s *Verifier) Subject(r mission.Record, a mission.Attempt, st mission.Step) mission.Snapshot {
	var snap mission.Snapshot
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	if e == nil {
		snap.Artifact, e = ledger.BoundedFile(p, 16<<20)
	}
	if e == nil {
		_, e = postedEvidence(a)
	}
	snap.ArtifactErr = e
	if e == nil {
		snap.ArtifactHash = mission.Digest(snap.Artifact)
	}
	input := snap
	if a.Briefing && snap.ArtifactErr == nil {
		input.ArtifactHash = mission.Digest([]byte(ledger.ParseBriefing(string(snap.Artifact)).Text))
	}
	full, e := s.Checks.Fingerprint(a, st, input)
	if e != nil {
		snap.RepoErr = e
		return snap
	}
	full.ArtifactHash = snap.ArtifactHash
	if claims.ManagedStep(r, a) {
		branch, branchErr := s.Checkouts.Branch(a.Cwd)
		head, headErr := s.Refs.Ref(a.Cwd, branch)
		full.Hash = mission.Digest([]byte(full.Hash + "\n" + branch + "\n" + head))
		if branchErr != nil || headErr != nil {
			full.RepoErr = mission.Problem("worktree_mismatch", "cannot identify the checked-out step commit in %s", a.Cwd)
		}
	}
	return full
}

func (s *Verifier) Verified(r mission.Record, a mission.Attempt) bool {
	if len(a.Verifications) == 0 {
		return false
	}
	st := r.AttemptDefinition(a)
	return mission.Verified(a, st, s.Subject(r, a, st), func(rel string) ([]byte, error) {
		p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, rel)
		if e != nil {
			return nil, e
		}
		return ledger.BoundedFile(p, 16<<20)
	})
}

func postedEvidence(a mission.Attempt) ([]string, error) {
	var refs []string
	for _, ev := range a.Evidence {
		data, err := ledger.BoundedFile(ev.Path, 16<<20)
		if err != nil || mission.Digest(data) != ev.Hash {
			return nil, mission.Problem("evidence_changed", "posted evidence changed or is unavailable: %s", ev.Path)
		}
		refs = append(refs, ev.Path+" sha256="+ev.Hash)
	}
	return refs, nil
}
