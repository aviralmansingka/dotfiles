package main

import (
	"cmp"

	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
)

func cmdAsk(a Args, s *missions.App) (any, error) {
	if a.Has("list") {
		return s.Asks(a.At(1))
	}
	if len(a.Pos) > 3 || a.At(2) != "" && a.Get("step") != "" && a.At(2) != a.Get("step") {
		return nil, mission.Problem("usage", "mission ask HANDLE STEP --text QUESTION")
	}
	author, err := missions.Actor(busProfile(a))
	if err != nil {
		return nil, err
	}
	return s.Ask(a.At(1), missions.AskInput{Text: a.Get("text"), Step: cmp.Or(a.At(2), a.Get("step")), Attempt: a.Get("attempt"), Kind: a.Get("kind"), Author: author, To: a.Get("to"), Options: a.Flags["option"], Recommend: a.Get("recommend"), IdempotencyKey: a.Get("idempotency-key")})
}
