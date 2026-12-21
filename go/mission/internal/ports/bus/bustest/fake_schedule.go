package bustest

import (
	"context"
	"fmt"
	"maps"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func (f *Fake) Schedule(_ context.Context, in bus.ScheduleInput) (bus.Schedule, error) {
	if err := bus.ValidSchedule(in); err != nil {
		return bus.Schedule{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	channel := in.Channel
	if in.Re != 0 {
		root, ok := f.find(in.Re)
		if !ok {
			return bus.Schedule{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, in.Re)
		}
		if root.Re != 0 || channel != "" && channel != root.Channel {
			return bus.Schedule{}, fmt.Errorf("%w: message %d is not a thread root in %q", bus.ErrInvalid, in.Re, channel)
		}
		channel = root.Channel
	}
	at := in.At.UTC()
	sch := bus.Schedule{ID: int64(len(f.schedules) + 1), Author: in.Author, Channel: channel, Re: in.Re, Text: in.Text,
		Labels: maps.Clone(in.Labels), NextAt: &at, EverySecs: int64(in.Every / time.Second), Weekdays: in.Weekdays, TimesLeft: in.Times,
		CreatedAt: time.Now().UTC()}
	if len(sch.Labels) == 0 {
		sch.Labels = nil
	}
	if !in.Until.IsZero() {
		until := in.Until.UTC()
		sch.Until = &until
	}
	f.schedules = append(f.schedules, sch)
	return sch, nil
}

func (f *Fake) Schedules(_ context.Context, filter bus.ScheduleFilter) ([]bus.Schedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []bus.Schedule
	for _, sch := range f.schedules {
		if (filter.Author == "" || sch.Author == filter.Author) && (filter.IncludeDone || !sch.Done()) {
			out = append(out, sch)
		}
	}
	return out, nil
}

func (f *Fake) CancelSchedule(_ context.Context, actor string, id int64) (bus.Schedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id < 1 || int(id) > len(f.schedules) || f.schedules[id-1].Author != actor {
		return bus.Schedule{}, fmt.Errorf("%w: schedule s%d", bus.ErrNotFound, id)
	}
	sch := &f.schedules[id-1]
	if sch.CanceledAt == nil {
		at := time.Now().UTC()
		sch.NextAt, sch.CanceledAt = nil, &at
	}
	return *sch, nil
}

func (f *Fake) SendDue(ctx context.Context, now time.Time) (int, error) {
	f.sending.Lock()
	defer f.sending.Unlock()
	f.mu.Lock()
	var due []bus.Schedule
	for _, sch := range f.schedules {
		if sch.NextAt != nil && !sch.NextAt.After(now) {
			due = append(due, sch)
		}
	}
	f.mu.Unlock()
	sent := 0
	for _, sch := range due {
		actors, _ := f.Actors(ctx)
		in := sch.PostInput()
		var err error
		if in.Mentions, err = bus.ResolveMentions(in.Channel, sch.Author, sch.Text, actors); err != nil {
			return sent, err
		}
		res, err := f.Post(ctx, in)
		if err != nil {
			return sent, fmt.Errorf("schedule s%d: %w", sch.ID, err)
		}
		if !res.Duplicate {
			sent++
		}
		f.mu.Lock()
		if cur := f.schedules[sch.ID-1]; cur.N == sch.N && cur.NextAt != nil {
			f.schedules[sch.ID-1] = cur.Advance(now)
		}
		f.mu.Unlock()
	}
	return sent, nil
}
