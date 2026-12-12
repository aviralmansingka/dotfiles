package vaultfs

import (
	"path/filepath"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/tracker"
)

func (s *Store) Sync(tracker.Record, tracker.Event) (*mission.Ticket, error) {
	return nil, nil
}

func (s *Store) WriteDefinition(handle string, data []byte) error {
	d, err := s.Dir(handle)
	if err != nil {
		return err
	}
	return platform.AtomicWrite(filepath.Join(d, "mission.md"), data)
}

func (s *Store) Flush(handle string, send func(mission.Record, mission.PendingSync) (*mission.Ticket, error)) error {
	return s.lockedKey(s.Vault+"\x00tracker/"+handle, func() error {
		r, err := s.Read(handle)
		if err != nil {
			return err
		}
		for _, pending := range r.State.Outbox {
			ticket, err := send(r, pending)
			if err != nil {
				return err
			}
			err = s.locked(func() error {
				current, err := s.Read(handle)
				if err != nil {
					return err
				}
				q := current.State.Outbox
				if len(q) == 0 || q[0].ID != pending.ID {
					return mission.Problem("revision_conflict", "tracker queue changed during sync")
				}
				current.State.Outbox = q[1:]
				if ticket != nil {
					current.State.Ticket = ticket
				}
				b, err := platform.Markdown(current.State, stateBody(current))
				if err != nil {
					return err
				}
				d, err := s.Dir(handle)
				if err != nil {
					return err
				}
				r = current
				return platform.AtomicWrite(filepath.Join(d, "state.md"), b)
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}
