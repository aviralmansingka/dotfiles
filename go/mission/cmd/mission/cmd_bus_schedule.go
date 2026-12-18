package main

import (
	"context"
	"strconv"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
)

func runSchedule(ctx context.Context, s bus.Store, a platform.Args, actor, base string, out busResponse) error {
	out["next"] = base + " schedules"
	switch {
	case a.At(0) == "schedules" && a.At(1) == "run":
		if len(a.Pos) != 2 {
			return mission.Problem("usage", "schedules run takes no arguments")
		}
		n, err := s.SendDue(ctx, platform.Now())
		out["sent"] = n
		return err
	case a.At(0) == "schedules":
		if len(a.Pos) != 1 {
			return mission.Problem("usage", "schedules [--all] | schedules run")
		}
		f := bus.ScheduleFilter{Author: actor}
		if a.Has("all") {
			f = bus.ScheduleFilter{IncludeDone: true}
		}
		list, err := s.Schedules(ctx, f)
		out["schedules"] = jsonList(list)
		return err
	case a.At(1) == "cancel":
		if len(a.Pos) != 3 {
			return mission.Problem("usage", "schedule cancel sN")
		}
		id, err := bus.ParseScheduleID(a.At(2))
		if err != nil {
			return err
		}
		sch, err := s.CancelSchedule(ctx, actor, id)
		out["schedule"] = sch
		return err
	}
	in, err := cliScheduleInput(ctx, s, a, actor, platform.Now())
	if err != nil {
		return err
	}
	sch, err := s.Schedule(ctx, in)
	if err != nil {
		return err
	}
	out["schedule"] = sch
	out["next"] = base + " schedule cancel s" + strconv.FormatInt(sch.ID, 10)
	return nil
}

func cliScheduleInput(ctx context.Context, s bus.Store, a platform.Args, actor string, now time.Time) (bus.ScheduleInput, error) {
	in := bus.ScheduleInput{Author: actor, Text: a.At(2)}
	target := a.At(1)
	if target == "" || len(a.Pos) != 3 {
		return in, mission.Problem("usage", "schedule CHANNEL|ID TEXT (--in D | --at T | --every D)")
	}
	if decimal(target) {
		id, err := positiveID(target, "message id")
		if err != nil {
			return in, err
		}
		thread, err := s.Read(ctx, bus.ReadFilter{Thread: id, Limit: 1})
		if err != nil {
			return in, err
		}
		in.Re = thread[0].ID
	} else {
		in.Channel = target
	}
	has := func(k string) bool { _, ok := a.Flags[k]; return ok }
	if has("in") && has("at") || !has("in") && !has("at") && !has("every") {
		return in, mission.Problem("usage", "schedule needs one of --in D or --at T, or --every D")
	}
	var err error
	if has("every") {
		if in.Every, in.Weekdays, err = bus.ParseEvery(a.Get("every")); err != nil {
			return in, mission.Problem("usage", "--every %v", err)
		}
		in.At = now.Add(in.Every)
	}
	switch {
	case has("in"):
		d, err := positiveDuration(a, "in")
		if err != nil {
			return in, err
		}
		in.At = now.Add(d)
	case has("at"):
		if in.At, err = scheduleTime(a, "at", now); err != nil {
			return in, err
		}
	}
	if in.Weekdays {
		in.At = bus.SkipWeekend(in.At)
	}
	if n := btoi(has("until")) + btoi(has("for")) + btoi(has("times")); n > 1 || n == 1 && !has("every") {
		return in, mission.Problem("usage", "use at most one of --until, --for, --times, and only with --every")
	}
	switch {
	case has("until"):
		in.Until, err = scheduleTime(a, "until", now)
	case has("for"):
		var d time.Duration
		d, err = positiveDuration(a, "for")
		in.Until = in.At.Add(d)
	case has("times"):
		in.Times, err = positiveInt(a, "times")
	}
	if err != nil {
		return in, err
	}
	if _, in.Labels, err = busLabels(a.Flags["label"], false); err != nil {
		return in, err
	}
	actors, err := s.Actors(ctx)
	if err != nil {
		return in, err
	}
	_, err = bus.ResolveMentions(actor, in.Text, append(actors, bus.Actor{ID: actor}))
	return in, err
}

func scheduleTime(a platform.Args, flag string, now time.Time) (time.Time, error) {
	if t, err := bus.ParseAt(a.Get(flag), now); err == nil {
		return t, nil
	}
	return time.Time{}, mission.Problem("usage", "--%s requires a time like 17:00, tomorrow 9:00, 2026-01-02T15:04:05Z or local 2026-01-02T15:04, got %q", flag, a.Get(flag))
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
