package mission

import (
	"bytes"
	"encoding/json"
	"maps"
	"unicode/utf8"
)

type Checker interface {
	Fingerprint(attempt Attempt, step Step, snap Snapshot) (Snapshot, error)
	Run(name, cwd string, snap Snapshot) (CheckResult, []byte, error)
}

type Snapshot struct {
	Hash         string
	ArtifactHash string
	Artifact     []byte
	ArtifactErr  error
	RepoErr      error
}

const (
	CheckNonemptyArtifact = "nonempty-artifact"
	CheckJSONValid        = "json-valid"
	CheckGoTest           = "go-test"
)

const BlockedSummary = "Earlier required check did not pass"

func Blocks(verdict Verdict) bool { return verdict != VerdictPassed }

func PureCheck(name string, snap Snapshot) (verdict Verdict, summary string, ok bool) {
	switch name {
	case CheckNonemptyArtifact:
		verdict, summary = nonemptyArtifact(snap)
		return verdict, summary, true
	case CheckJSONValid:
		verdict, summary = jsonValid(snap)
		return verdict, summary, true
	}
	return "", "", false
}

func nonemptyArtifact(snap Snapshot) (Verdict, string) {
	if snap.ArtifactErr != nil {
		return VerdictFailed, "Result unavailable: " + snap.ArtifactErr.Error()
	}
	if !utf8.Valid(snap.Artifact) || len(bytes.TrimSpace(snap.Artifact)) == 0 {
		return VerdictFailed, "Result must contain non-whitespace UTF-8 text"
	}
	return VerdictPassed, "Nonempty UTF-8 result exists"
}

func jsonValid(snap Snapshot) (Verdict, string) {
	if !json.Valid(snap.Artifact) {
		return VerdictFailed, "Result is not one valid JSON value"
	}
	return VerdictPassed, "Result parses as one JSON value"
}

func DefinitionHash(st Step) string {
	if _, ok := st.Labels[JudgeModelLabel]; ok {
		st.Labels = maps.Clone(st.Labels)
		delete(st.Labels, JudgeModelLabel)
	}
	b, _ := json.Marshal(st)
	return Digest(b)
}

func AllPassed(v Verification, st Step) bool {
	if v.Ended == "" || v.DefinitionHash != DefinitionHash(st) || len(v.Results) != len(StepChecks(st)) {
		return false
	}
	for i, c := range StepChecks(st) {
		if _, advisory := Advisory(c); v.Results[i].Check != c || (v.Results[i].Verdict != VerdictPassed && !advisory) {
			return false
		}
	}
	return true
}

func Verified(a Attempt, st Step, snap Snapshot, read func(rel string) ([]byte, error)) bool {
	if len(a.Verifications) == 0 {
		return false
	}
	v := a.Verifications[len(a.Verifications)-1]
	if !AllPassed(v, st) || snap.Hash != v.SubjectHash {
		return false
	}
	for _, c := range v.Results {
		if c.Version != "1" || len(c.Evidence) == 0 {
			return false
		}
		for _, ev := range c.Evidence {
			b, e := read(ev.Path)
			if e != nil || Digest(b) != ev.Hash {
				return false
			}
		}
	}
	return true
}
