package main

import (
	"fmt"
	"strings"

	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/domain/mission"
)

type holotableCheckpoints struct{ vault string }

func holotableAllow(actor, action string) error {
	_, profile, _ := strings.Cut(actor, "/")
	a := Args{Flags: map[string][]string{"as": {profile}}, Pos: []string{action}}
	return authorize(action, a)
}

func (c holotableCheckpoints) Accept(handle, checkpoint, note, actor string) (string, error) {
	if e := holotableAllow(actor, "accept"); e != nil {
		return "", e
	}
	s, e := loadApp(c.vault, "mission accept")
	if e != nil {
		return "", e
	}
	out, e := s.review().Accept(handle, checkpoint, note, actor)
	if e != nil {
		return "", e
	}
	return checkpointResult(checkpoint, out), nil
}

func (c holotableCheckpoints) SendBack(handle, checkpoint, note, actor string) (string, error) {
	if e := holotableAllow(actor, "retry"); e != nil {
		return "", e
	}
	s, e := loadApp(c.vault, "mission retry")
	if e != nil {
		return "", e
	}
	r, e := s.ledger().Load(handle)
	if e != nil {
		return "", e
	}
	step := ""
	for _, cp := range r.Mission.Checkpoints {
		if cp.ID == checkpoint {
			step = cp.After
		}
	}
	if step == "" {
		return "", mission.Problem("not_found", "%s has no checkpoint %s", handle, checkpoint)
	}
	_, profile, _ := strings.Cut(actor, "/")
	claim, e := s.runs().Retry(handle, step, profile, note)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%s sent back: %s starts over as run %s", checkpoint, step, claim.Attempt.ID), nil
}

func checkpointResult(checkpoint string, out any) string {
	v, ok := out.(review.DecisionView)
	switch {
	case !ok:
		return checkpoint + " approved"
	case v.AlreadyDecided:
		return checkpoint + " was already approved"
	case v.State.Status == mission.StatusSucceeded:
		return checkpoint + " approved: " + v.Handle + " succeeded"
	case v.State.Current != "":
		return checkpoint + " approved: " + v.State.Current + " is next"
	}
	return checkpoint + " approved: " + v.Handle + " is " + string(v.State.Status)
}
