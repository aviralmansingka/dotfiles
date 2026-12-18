package bus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/platform"
)

const (
	LabelSchedule  = "mission.schedule"
	LabelScheduleN = "mission.schedule.n"
)

type Schedule struct {
	ID         int64             `json:"id"`
	Author     string            `json:"author"`
	Channel    string            `json:"channel"`
	Re         int64             `json:"re,omitempty"`
	Text       string            `json:"text"`
	Labels     map[string]string `json:"labels,omitempty"`
	NextAt     *time.Time        `json:"next_at,omitempty"`
	EverySecs  int64             `json:"every_s,omitempty"`
	Until      *time.Time        `json:"until_at,omitempty"`
	TimesLeft  int               `json:"times_left,omitempty"`
	N          int               `json:"n"`
	CanceledAt *time.Time        `json:"canceled_at,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
}

type ScheduleInput struct {
	Author  string
	Channel string
	Re      int64
	Text    string
	Labels  map[string]string
	At      time.Time
	Every   time.Duration
	Until   time.Time
	Times   int
}

type ScheduleFilter struct {
	Author      string
	IncludeDone bool
}

func ValidSchedule(in ScheduleInput) error {
	if err := ValidActor(in.Author); err != nil {
		return err
	}
	if strings.TrimSpace(in.Text) == "" {
		return fmt.Errorf("%w: empty text", ErrInvalid)
	}
	if in.Channel != "" {
		if err := ValidChannel(in.Channel); err != nil {
			return err
		}
	}
	if in.Channel == "" && in.Re == 0 {
		return fmt.Errorf("%w: a schedule needs a channel or a thread", ErrInvalid)
	}
	if in.Re < 0 {
		return fmt.Errorf("%w: negative message id", ErrInvalid)
	}
	if err := ValidLabels(in.Labels, false); err != nil {
		return err
	}
	switch {
	case in.At.IsZero():
		return fmt.Errorf("%w: a schedule needs a first send time", ErrInvalid)
	case in.Every != 0 && (in.Every < time.Second || in.Every%time.Second != 0):
		return fmt.Errorf("%w: repeat interval %s is not a whole number of seconds", ErrInvalid, in.Every)
	case in.Times < 0:
		return fmt.Errorf("%w: times %d", ErrInvalid, in.Times)
	case in.Every == 0 && (!in.Until.IsZero() || in.Times != 0):
		return fmt.Errorf("%w: an end needs a repeat interval", ErrInvalid)
	case !in.Until.IsZero() && in.Until.Before(in.At):
		return fmt.Errorf("%w: the schedule ends before it starts", ErrInvalid)
	}
	return nil
}

func (s Schedule) Done() bool { return s.NextAt == nil }

func (s Schedule) Key() string {
	return "sched:" + strconv.FormatInt(s.ID, 10) + ":" + strconv.Itoa(s.N)
}

func (s Schedule) PostInput() PostInput {
	labels := maps.Clone(s.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels[LabelSchedule] = "s" + strconv.FormatInt(s.ID, 10)
	labels[LabelScheduleN] = strconv.Itoa(s.N)
	return PostInput{Channel: s.Channel, Re: s.Re, Author: s.Author, Text: s.Text, Labels: labels,
		IdempotencyKey: s.Key(), Reserved: true}
}

func (s Schedule) Advance(now time.Time) Schedule {
	s.N++
	if s.TimesLeft > 0 {
		s.TimesLeft--
		if s.TimesLeft == 0 {
			s.NextAt = nil
			return s
		}
	}
	if s.EverySecs == 0 || s.NextAt == nil {
		s.NextAt = nil
		return s
	}
	every := time.Duration(s.EverySecs) * time.Second
	next := s.NextAt.Add(every)
	if next.Before(now) || next.Equal(now) {
		next = next.Add(now.Sub(next).Truncate(every) + every)
	}
	if s.Until != nil && next.After(*s.Until) {
		s.NextAt = nil
		return s
	}
	s.NextAt = &next
	return s
}

func ParseScheduleID(arg string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(arg, "s"), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w: schedule id %q (want sN)", ErrInvalid, arg)
	}
	return id, nil
}

var scheduleLayouts = []string{time.RFC3339, "2006-01-02T15:04"}

func ParseAt(s string, now time.Time) (time.Time, error) {
	for _, layout := range scheduleLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	day, clock, tomorrow := now.Local(), s, false
	if rest, ok := strings.CutPrefix(s, "tomorrow "); ok {
		day, clock, tomorrow = day.AddDate(0, 0, 1), strings.TrimSpace(rest), true
	}
	hm, err := time.Parse("15:04", clock)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: time %q (want 30m, 17:00, tomorrow 9:00, or 2026-01-02T15:04)", ErrInvalid, s)
	}
	at := time.Date(day.Year(), day.Month(), day.Day(), hm.Hour(), hm.Minute(), 0, 0, time.Local)
	if !tomorrow && !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at, nil
}

func ParseWhen(s string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return time.Time{}, fmt.Errorf("%w: duration %q is not positive", ErrInvalid, s)
		}
		return now.Add(d), nil
	}
	return ParseAt(s, now)
}

// DueSender is a store whose server sends due schedules on its own clock.
type DueSender interface{ ServerSendsDue() bool }

func WaitSending(ctx context.Context, s Store, after int64, wait func(context.Context, int64) (int64, error)) (int64, error) {
	if d, ok := s.(DueSender); ok && d.ServerSendsDue() {
		return wait(ctx, after)
	}
	for {
		if _, err := s.SendDue(ctx, platform.Now()); err != nil {
			return 0, err
		}
		tick, cancel := context.WithTimeout(ctx, time.Second)
		head, err := wait(tick, after)
		cancel()
		if err == nil || ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
			return head, err
		}
	}
}
