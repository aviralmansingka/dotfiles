package main

import (
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func attemptDefinition(r mission.Record, a mission.Attempt) mission.Step {
	if a.Definition != nil {
		return *a.Definition
	}
	i, _ := stepIndex(r.Mission, a.Step)
	if i >= 0 {
		return r.Mission.Steps[i]
	}
	return mission.Step{}
}

func (s *App) subject(r mission.Record, a mission.Attempt, st mission.Step) mission.Snapshot {
	var snap mission.Snapshot
	p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	if e == nil {
		snap.Artifact, e = platform.BoundedFile(p, 16<<20)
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
		input.ArtifactHash = mission.Digest([]byte(parseBriefing(string(snap.Artifact)).text))
	}
	full, e := s.Checks.Fingerprint(a, st, input)
	if e != nil {
		snap.RepoErr = e
		return snap
	}
	full.ArtifactHash = snap.ArtifactHash
	if managedStep(r, a) {
		branch, branchErr := s.Catalog.Branch(a.Cwd)
		head, headErr := s.Catalog.Ref(a.Cwd, branch)
		full.Hash = mission.Digest([]byte(full.Hash + "\n" + branch + "\n" + head))
		if branchErr != nil || headErr != nil {
			full.RepoErr = mission.Problem("worktree_mismatch", "cannot identify the checked-out step commit in %s", a.Cwd)
		}
	}
	return full
}

func (s *App) verified(r mission.Record, a mission.Attempt) bool {
	if len(a.Verifications) == 0 {
		return false
	}
	st := attemptDefinition(r, a)
	return mission.Verified(a, st, s.subject(r, a, st), func(rel string) ([]byte, error) {
		p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, rel)
		if e != nil {
			return nil, e
		}
		return platform.BoundedFile(p, 16<<20)
	})
}
