package main

import (
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func cmdAsk(a platform.Args, s *App) (any, error) {
	if a.Has("list") {
		return s.asks(a.At(1))
	}
	if len(a.Pos) > 3 || a.At(2) != "" && a.Get("step") != "" && a.At(2) != a.Get("step") {
		return nil, mission.Problem("usage", "mission ask HANDLE STEP --text QUESTION")
	}
	author, err := busActor(busProfile(a))
	if err != nil {
		return nil, err
	}
	return s.ask(a.At(1), askInput{Text: a.Get("text"), Step: platform.Fallback(a.At(2), a.Get("step")), Attempt: a.Get("attempt"), Kind: a.Get("kind"), Author: author, To: a.Get("to"), Options: a.Flags["option"], Recommend: a.Get("recommend"), IdempotencyKey: a.Get("idempotency-key")})
}
