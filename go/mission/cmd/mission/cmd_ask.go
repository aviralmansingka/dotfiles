package main

import (
	"cmp"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/domain/mission"
)

func cmdAsk(a Args, s *app) (any, error) {
	if a.Has("list") {
		return s.asks().Asks(a.At(1))
	}
	if len(a.Pos) > 3 || a.At(2) != "" && a.Get("step") != "" && a.At(2) != a.Get("step") {
		return nil, mission.Problem("usage", "mission ask HANDLE STEP --text QUESTION")
	}
	author, err := ledger.Actor(busProfile(a))
	if err != nil {
		return nil, err
	}
	return s.asks().Ask(a.At(1), review.AskInput{Text: a.Get("text"), Step: cmp.Or(a.At(2), a.Get("step")), Attempt: a.Get("attempt"), Kind: a.Get("kind"), Author: author, To: a.Get("to"), Options: a.Flags["option"], Recommend: a.Get("recommend"), Multi: a.Has("multi"), IdempotencyKey: a.Get("idempotency-key")})
}
