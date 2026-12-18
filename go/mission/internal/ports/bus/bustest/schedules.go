package bustest

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

var schedBase = time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)

func sendDue(t *testing.T, s bus.Store, at time.Duration) int {
	t.Helper()
	return ok(s.SendDue(context.Background(), schedBase.Add(at))).get(t)
}

func scheduled(t *testing.T, s bus.Store, sch bus.Schedule) []bus.Message {
	t.Helper()
	return ok(s.Read(context.Background(), bus.ReadFilter{Labels: map[string]string{bus.LabelSchedule: "s" + itoa(sch.ID)}})).get(t)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func schedules(t *testing.T, f Factory) {
	t.Run("OnceExactlyOnceUnderConcurrentDrains", func(t *testing.T) {
		a, open := f(t)
		b := open(t)
		ctx := context.Background()
		sch := ok(a.Schedule(ctx, bus.ScheduleInput{Author: "ana/captain", Channel: "ops", Text: "standup",
			Labels: map[string]string{"kind": "reminder"}, At: schedBase.Add(time.Hour)})).get(t)
		if sch.ID <= 0 || sch.Channel != "ops" || sch.NextAt == nil || !sch.NextAt.Equal(schedBase.Add(time.Hour)) || sch.N != 0 {
			t.Fatalf("schedule = %+v", sch)
		}
		if n := sendDue(t, a, 59*time.Minute); n != 0 || len(scheduled(t, a, sch)) != 0 {
			t.Fatalf("sent %d at +59m", n)
		}
		var wg sync.WaitGroup
		sent := make(chan int, 2)
		for _, s := range []bus.Store{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				n, err := s.SendDue(ctx, schedBase.Add(time.Hour))
				if err != nil {
					t.Error(err)
				}
				sent <- n
			}()
		}
		wg.Wait()
		if x, y := <-sent, <-sent; x+y != 1 {
			t.Fatalf("concurrent drains sent %d and %d", x, y)
		}
		got := scheduled(t, b, sch)
		if len(got) != 1 || got[0].Author != "ana/captain" || got[0].Text != "standup" || got[0].Channel != "ops" ||
			got[0].Labels["kind"] != "reminder" || got[0].Labels[bus.LabelScheduleN] != "0" || got[0].IdempotencyKey != sch.Key() {
			t.Fatalf("posts = %+v", got)
		}
		if n := sendDue(t, a, 2*time.Hour); n != 0 {
			t.Fatalf("a one-shot sent again: %d", n)
		}
		if active := ok(a.Schedules(ctx, bus.ScheduleFilter{})).get(t); len(active) != 0 {
			t.Fatalf("active = %+v", active)
		}
		all := ok(a.Schedules(ctx, bus.ScheduleFilter{Author: "ana/captain", IncludeDone: true})).get(t)
		if len(all) != 1 || all[0].NextAt != nil || all[0].N != 1 {
			t.Fatalf("all = %+v", all)
		}
	})
	t.Run("RepeatsTimesThenStops", func(t *testing.T) {
		s, _ := f(t)
		ctx := context.Background()
		root := post(t, s, bus.PostInput{Channel: "ops", Author: "bo", Text: "root"})
		sch := ok(s.Schedule(ctx, bus.ScheduleInput{Author: "ana", Re: root.ID, Text: "ping", At: schedBase.Add(30 * time.Minute),
			Every: 30 * time.Minute, Times: 2})).get(t)
		if sch.Channel != "ops" || sch.EverySecs != 1800 || sch.TimesLeft != 2 {
			t.Fatalf("schedule = %+v", sch)
		}
		if sendDue(t, s, 30*time.Minute) != 1 {
			t.Fatal("first send")
		}
		mid := ok(s.Schedules(ctx, bus.ScheduleFilter{})).get(t)
		if len(mid) != 1 || !mid[0].NextAt.Equal(schedBase.Add(time.Hour)) || mid[0].TimesLeft != 1 || mid[0].N != 1 {
			t.Fatalf("after one send = %+v", mid)
		}
		if sendDue(t, s, time.Hour) != 1 || sendDue(t, s, 90*time.Minute) != 0 {
			t.Fatal("second send")
		}
		got := scheduled(t, s, sch)
		if len(got) != 2 || got[0].Re != root.ID || got[1].Labels[bus.LabelScheduleN] != "1" {
			t.Fatalf("posts = %+v", got)
		}
		done := ok(s.Schedules(ctx, bus.ScheduleFilter{IncludeDone: true})).get(t)
		if len(done) != 1 || done[0].NextAt != nil {
			t.Fatalf("done = %+v", done)
		}
	})
	t.Run("MissedRepeatsCollapseAndUntilEnds", func(t *testing.T) {
		s, _ := f(t)
		ctx := context.Background()
		sch := ok(s.Schedule(ctx, bus.ScheduleInput{Author: "ana", Channel: "ops", Text: "tick", At: schedBase.Add(10 * time.Minute),
			Every: 10 * time.Minute, Until: schedBase.Add(45 * time.Minute)})).get(t)
		if sendDue(t, s, 35*time.Minute) != 1 {
			t.Fatal("catch-up send")
		}
		next := ok(s.Schedules(ctx, bus.ScheduleFilter{})).get(t)
		if len(next) != 1 || !next[0].NextAt.Equal(schedBase.Add(40*time.Minute)) {
			t.Fatalf("after catch-up = %+v", next)
		}
		if sendDue(t, s, 40*time.Minute) != 1 || sendDue(t, s, 50*time.Minute) != 0 || len(scheduled(t, s, sch)) != 2 {
			t.Fatal("until did not end the schedule")
		}
	})
	t.Run("WeekdaysSkipTheWeekend", func(t *testing.T) {
		s, _ := f(t)
		ctx := context.Background()
		thursday := time.Date(2030, 1, 3, 9, 0, 0, 0, time.Local)
		sch := ok(s.Schedule(ctx, bus.ScheduleInput{Author: "ana", Channel: "ops", Text: "standup", At: thursday,
			Every: 24 * time.Hour, Weekdays: true})).get(t)
		if !sch.Weekdays || sch.Repeat() != "every weekday 09:00" {
			t.Fatalf("schedule = %+v, %q", sch, sch.Repeat())
		}
		for _, day := range []time.Time{thursday, thursday.AddDate(0, 0, 1)} {
			if n := ok(s.SendDue(ctx, day)).get(t); n != 1 {
				t.Fatalf("send on %s = %d", day.Weekday(), n)
			}
		}
		next := ok(s.Schedules(ctx, bus.ScheduleFilter{})).get(t)
		if len(next) != 1 || !next[0].NextAt.Equal(thursday.AddDate(0, 0, 4)) {
			t.Fatalf("after Friday = %+v", next)
		}
		if n := ok(s.SendDue(ctx, thursday.AddDate(0, 0, 3))).get(t); n != 0 {
			t.Fatalf("sent on a Sunday: %d", n)
		}
		if _, err := s.Schedule(ctx, bus.ScheduleInput{Author: "ana", Channel: "ops", Text: "x", At: thursday, Weekdays: true}); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("weekdays without a repeat: %v", err)
		}
	})
	t.Run("Cancel", func(t *testing.T) {
		s, _ := f(t)
		ctx := context.Background()
		sch := ok(s.Schedule(ctx, bus.ScheduleInput{Author: "ana", Channel: "ops", Text: "x", At: schedBase, Every: time.Minute})).get(t)
		if _, err := s.CancelSchedule(ctx, "bo", sch.ID); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("cancel by another actor: %v", err)
		}
		c := ok(s.CancelSchedule(ctx, "ana", sch.ID)).get(t)
		if c.NextAt != nil || c.CanceledAt == nil {
			t.Fatalf("canceled = %+v", c)
		}
		if sendDue(t, s, time.Hour) != 0 || len(scheduled(t, s, sch)) != 0 {
			t.Fatal("a canceled schedule sent")
		}
	})
	t.Run("Validation", func(t *testing.T) {
		s, _ := f(t)
		ctx := context.Background()
		for _, in := range []bus.ScheduleInput{
			{Author: "ana", Channel: "ops", Text: "x"},
			{Author: "ana", Channel: "ops", Text: " ", At: schedBase},
			{Author: "ana", Text: "x", At: schedBase},
			{Author: "ana", Channel: "ops", Text: "x", At: schedBase, Times: 2},
			{Author: "ana", Channel: "ops", Text: "x", At: schedBase, Every: 1500 * time.Millisecond},
			{Author: "ana", Channel: "ops", Text: "x", At: schedBase, Labels: map[string]string{bus.LabelSchedule: "s9"}},
		} {
			if _, err := s.Schedule(ctx, in); err == nil {
				t.Errorf("accepted %+v", in)
			}
		}
		if _, err := s.Schedule(ctx, bus.ScheduleInput{Author: "ana", Re: 99, Text: "x", At: schedBase}); !errors.Is(err, bus.ErrNotFound) {
			t.Errorf("missing thread: %v", err)
		}
	})
}

func scheduleReachesOwnInbox(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	ok(s.Schedule(ctx, bus.ScheduleInput{Author: "ana/trooper", Channel: "ops", Text: "check the build", At: schedBase})).get(t)
	sendDue(t, s, 0)
	got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "ana/trooper", UnreadOnly: true})).get(t)
	if len(got) != 1 || got[0].Message.Text != "check the build" || got[0].Message.Author != "ana/trooper" {
		t.Fatalf("own inbox = %+v", got)
	}
}
