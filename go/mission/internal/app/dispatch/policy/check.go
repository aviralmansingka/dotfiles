package policy

import (
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type Check string

func (c Check) Valid() error {
	if c == "" {
		return nil
	}
	_, err := mission.ParseCheckEvery(string(c))
	return err
}

func (c Check) Every() time.Duration {
	if d, err := mission.ParseCheckEvery(string(c)); err == nil {
		return d
	}
	return mission.DefaultCheckEvery
}
