package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func TestProjectCommandsAddListAndRemove(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	s, e := openApp(t, t.TempDir())
	must(t, e)
	if _, e := cli(t, s, "project", "add", "Missions", "--repo", "dotfiles", "--label", "project:missions"); !errors.Is(e, bus.ErrNotFound) {
		t.Fatalf("unregistered repo: %v", e)
	}
	_, e = s.Store.AddRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	if _, e := cli(t, s, "project", "add", "Missions"); e == nil {
		t.Fatal("add without --repo succeeded")
	}
	_, e = cli(t, s, "project", "add", "Missions", "--repo", "dotfiles", "--label", "project:missions")
	must(t, e)
	_, e = cli(t, s, "project", "add", "dotfiles", "--repo", "dotfiles")
	must(t, e)
	got, e := cli(t, s, "project", "list")
	must(t, e)
	want := []mission.Project{{Name: "Missions", Repo: "dotfiles", Label: "project:missions"}, {Name: "dotfiles", Repo: "dotfiles"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %+v", got)
	}
	_, e = cli(t, s, "project", "rm", "dotfiles")
	must(t, e)
	if _, e := cli(t, s, "project", "rm", "dotfiles"); !errors.Is(e, bus.ErrNotFound) {
		t.Fatalf("second rm: %v", e)
	}
}

func TestChannelsArchiveAndRestore(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	busOK(t, "ana", "post", "m/dotfiles/bus-store", "done")
	archived := busOK(t, "ana", "channels", "archive", "m/dotfiles/bus-store")
	if archived.Data.Next != "mission channels" {
		t.Fatalf("archive = %+v", archived.Data)
	}
	list := busOK(t, "ana", "channels").Data.Channels
	if len(list) != 1 || list[0].ArchivedAt == nil || list[0].ArchivedBy != "ana" {
		t.Fatalf("channels = %+v", list)
	}
	busOK(t, "ana", "channels", "restore", "m/dotfiles/bus-store")
	if list := busOK(t, "ana", "channels").Data.Channels; list[0].ArchivedAt != nil {
		t.Fatalf("restored = %+v", list)
	}
	if bad := busRun(t, "ana", "channels", "archive", "m/dotfiles/missing"); bad.OK || bad.Error.Code != "not_found" {
		t.Fatalf("missing = %+v", bad)
	}
}
