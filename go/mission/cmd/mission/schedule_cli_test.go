package main

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func scheduleRun(t *testing.T, argv ...string) (bool, map[string]json.RawMessage) {
	t.Helper()
	t.Setenv("USER", "ana")
	var code int
	out := captureStdout(t, func() { code = execute(argv) })
	var env struct {
		OK   bool                       `json:"ok"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("mission %v: %v\n%s", argv, err, out)
	}
	if env.OK != (code == 0) || len(env.Data["next"]) == 0 {
		t.Fatalf("mission %v: exit %d\n%s", argv, code, out)
	}
	return env.OK, env.Data
}

func scheduleOK(t *testing.T, argv ...string) map[string]json.RawMessage {
	t.Helper()
	ok, data := scheduleRun(t, argv...)
	if !ok {
		t.Fatalf("mission %v failed: %s", argv, data)
	}
	return data
}

func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return v
}

func TestScheduleCLIRoundTrip(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "captain-demo")

	later := decode[bus.Schedule](t, scheduleOK(t, "schedule", "ops", "standup", "--in", "1h", "--label", "kind=reminder")["schedule"])
	if later.Author != "ana/captain-demo" || later.NextAt == nil || time.Until(*later.NextAt) < 59*time.Minute || later.Labels["kind"] != "reminder" {
		t.Fatalf("schedule = %+v", later)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	due := decode[bus.Schedule](t, scheduleOK(t, "schedule", "ops", "check the build", "--at", past)["schedule"])
	repeat := decode[bus.Schedule](t, scheduleOK(t, "schedule", "ops", "tick", "--every", "10m", "--times", "3")["schedule"])
	if repeat.EverySecs != 600 || repeat.TimesLeft != 3 {
		t.Fatalf("repeat = %+v", repeat)
	}
	if got := decode[[]bus.Schedule](t, scheduleOK(t, "schedules")["schedules"]); len(got) != 3 {
		t.Fatalf("schedules = %+v", got)
	}
	if sent := decode[int](t, scheduleOK(t, "schedules", "run")["sent"]); sent != 1 {
		t.Fatalf("sent = %d", sent)
	}
	if sent := decode[int](t, scheduleOK(t, "schedules", "run")["sent"]); sent != 0 {
		t.Fatalf("second run sent %d", sent)
	}
	msgs := decode[[]bus.Message](t, scheduleOK(t, "read", "ops", "--label", bus.LabelSchedule+"=s"+strconv.FormatInt(due.ID, 10))["messages"])
	if len(msgs) != 1 || msgs[0].Text != "check the build" || msgs[0].Author != "ana/captain-demo" {
		t.Fatalf("posted = %+v", msgs)
	}
	inbox := decode[[]bus.InboxEntry](t, scheduleOK(t, "inbox", "--unread")["entries"])
	if len(inbox) != 1 || inbox[0].Message.ID != msgs[0].ID {
		t.Fatalf("own inbox = %+v", inbox)
	}

	canceled := decode[bus.Schedule](t, scheduleOK(t, "schedule", "cancel", "s"+strconv.FormatInt(repeat.ID, 10))["schedule"])
	if canceled.CanceledAt == nil || canceled.NextAt != nil {
		t.Fatalf("canceled = %+v", canceled)
	}
	if got := decode[[]bus.Schedule](t, scheduleOK(t, "schedules")["schedules"]); len(got) != 1 || got[0].ID != later.ID {
		t.Fatalf("pending = %+v", got)
	}
	if got := decode[[]bus.Schedule](t, scheduleOK(t, "schedules", "--all")["schedules"]); len(got) != 3 {
		t.Fatalf("all = %+v", got)
	}
	t.Setenv("MISSION_ACTOR", "trooper-demo-1")
	if ok, _ := scheduleRun(t, "schedule", "cancel", "s"+strconv.FormatInt(later.ID, 10)); ok {
		t.Fatal("another actor canceled the schedule")
	}
	for _, argv := range [][]string{
		{"schedule", "ops", "x"},
		{"schedule", "ops", "x", "--in", "1h", "--at", past},
		{"schedule", "ops", "x", "--in", "1h", "--times", "2"},
		{"schedule", "ops", "x", "--every", "1m", "--times", "2", "--for", "1h"},
		{"schedule", "ops", "x", "--every", "fortnight"},
		{"schedule", "ops", "x", "--at", "tomorrow"},
		{"schedule", "ops", "x @nobody", "--in", "1h"},
		{"schedule", "ops", "x", "--in", "1h", "--label", "mission.schedule=s1"},
		{"schedule", "cancel", "x1"},
	} {
		if ok, _ := scheduleRun(t, argv...); ok {
			t.Errorf("mission %v succeeded", argv)
		}
	}
}

func TestWaitSendsDueSchedules(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "captain-demo")
	past := time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
	scheduleOK(t, "schedule", "ops", "wake up", "--at", past)
	got := decode[bus.Message](t, scheduleOK(t, "wait", "ops", "--after", "0", "--timeout", "5s")["message"])
	if got.Text != "wake up" || got.Labels[bus.LabelScheduleN] != "0" {
		t.Fatalf("wait = %+v", got)
	}
}

func TestScheduleCLIEveryWeekday(t *testing.T) {
	t.Setenv("USER", "ana")
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "captain-demo")
	standup := decode[bus.Schedule](t, scheduleOK(t, "schedule", "ops", "standup", "--every", "weekday", "--at", "9:00")["schedule"])
	day := standup.NextAt.Local().Weekday()
	if !standup.Weekdays || standup.EverySecs != 86400 || standup.NextAt.Local().Format("15:04") != "09:00" || day == time.Saturday || day == time.Sunday {
		t.Fatalf("weekday standup = %+v", standup)
	}
	hourly := decode[bus.Schedule](t, scheduleOK(t, "schedule", "ops", "ping", "--every", "hour", "--times", "2")["schedule"])
	if hourly.EverySecs != 3600 || hourly.Weekdays || hourly.Repeat() != "every 1h, 2 left" {
		t.Fatalf("hourly = %+v", hourly)
	}
}
