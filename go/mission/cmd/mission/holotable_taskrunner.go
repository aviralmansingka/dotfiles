package main

import "mission.local/prototype/internal/domain/mission"

type holotableTaskRunner struct{ vault string }

func (r holotableTaskRunner) Run(actor string, argv ...string) error {
	a, e := parseArgs(append(argv, "--as", holotableProfile(actor)))
	if e != nil {
		return e
	}
	s, e := loadApp(r.vault, writeVerb(a.At(0), a))
	if e != nil {
		return e
	}
	out, e := dispatch(a.At(0), a, s)
	if e != nil {
		return e
	}
	if claim, ok := out.(mission.Claim); ok && a.At(0) == "claim" {
		return s.claims().Beat(claim.Handle, claim.Attempt.ID)
	}
	return nil
}
