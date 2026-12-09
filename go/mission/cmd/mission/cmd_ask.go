package main

import (
	"mission.local/prototype/internal/platform"
)

func cmdAsk(a platform.Args, s *App) (any, error) {
	if a.Has("list") {
		return s.asks(a.At(1))
	}
	return s.ask(a.At(1), askInput{Text: a.Get("text"), Step: a.Get("step"), Attempt: a.Get("attempt"), Kind: a.Get("kind")})
}
