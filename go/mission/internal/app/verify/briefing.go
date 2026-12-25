package verify

import (
	"fmt"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func (s *Verifier) writeBriefing(r mission.Record, a mission.Attempt, text string) error {
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	if e != nil {
		return e
	}
	if len(text) > ledger.ArtifactLimit {
		return mission.Problem("too_large", "briefing exceeds 16 MiB")
	}
	return s.Files.Write(p, []byte(text))
}

func checkBriefing(run mission.Verification, logs [][]byte) string {
	var b strings.Builder
	b.WriteString("\n## Checks\n")
	for i, res := range run.Results {
		name, advisory := mission.Advisory(res.Check)
		command := strings.TrimPrefix(name, mission.CmdCheckPrefix)
		if name == mission.CheckGoTest {
			command = "go test ./..."
		}
		if advisory {
			command += " (advisory)"
		}
		fmt.Fprintf(&b, "\n    %s\n    Verdict: %s\n", strings.ReplaceAll(command, "\n", "\n    "), res.Verdict)
		if len(logs[i]) != 0 {
			output := strings.ToValidUTF8(strings.ReplaceAll(string(logs[i]), "\x00", "�"), "�")
			lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
			fmt.Fprintf(&b, "    %s\n", strings.Join(lines[max(0, len(lines)-20):], "\n    "))
		} else {
			fmt.Fprintf(&b, "    %s\n", strings.ReplaceAll(res.Summary, "\n", "\n    "))
		}
	}
	return b.String()
}

func (s *Verifier) Merge(r mission.Record, a mission.Attempt) (retire func() error, e error) {
	retire = func() error { return claims.Retire(s.Worktree.Branches, r, a) }
	if !claims.ManagedStep(r, a) {
		return retire, nil
	}
	tip, e := s.Worktree.Tip(r, a)
	if e != nil {
		return nil, e
	}
	if e = s.Worktree.RequireCommitted(r, a.Cwd); e != nil {
		return nil, e
	}
	path, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	if e != nil {
		return nil, e
	}
	data, e := ledger.BoundedFile(path, ledger.ArtifactLimit)
	if e != nil {
		return nil, e
	}
	if mission.Digest(data) != a.ArtifactHash || !s.Verified(r, a) {
		return nil, mission.Problem("evidence_changed", "checked evidence or step commit changed before merging %s", a.Step)
	}
	brief := ledger.ParseBriefing(string(data))
	message := fmt.Sprintf("%s\n\nChecks\n%s\n\nEvidence\n%s", brief.Sections["summary"], brief.Sections["checks"], brief.Sections["evidence"])
	if extra := brief.Sections["additional evidence"]; extra != "" {
		message += "\n" + extra
	}
	return retire, s.Worktree.Squash(r, a, tip, strings.TrimSpace(message))
}
