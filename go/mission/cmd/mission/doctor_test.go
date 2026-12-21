package main

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
)

func doctorEnv(t *testing.T, loc string) {
	t.Helper()
	t.Setenv("MISSION_BUS", loc)
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("USER", "ana")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MISSION_GITHUB_APP_ID", "MISSION_GITHUB_INSTALLATION_ID", "MISSION_GITHUB_APP_PRIVATE_KEY", "MISSION_DISPATCH_CONFIG",
		"MISSION_LINEAR_CLIENT_ID", "MISSION_LINEAR_CLIENT_SECRET", "MISSION_LINEAR_REFRESH_TOKEN", "MISSION_LINEAR_STATE_KEY", "MISSION_LINEAR_STATE"} {
		t.Setenv(k, "")
	}
}

func doctorFileBus(t *testing.T) (string, *sqlitebus.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bus.db")
	s, err := openSQLite(context.Background(), path)
	must(t, err)
	t.Cleanup(func() { s.Close() })
	return path, s
}

func runDoctorCommand(t *testing.T, argv ...string) (int, string) {
	t.Helper()
	var code int
	out := captureStdout(t, func() { code = execute(append([]string{"doctor"}, argv...)) })
	return code, out
}

func TestDoctorCommandExitsNonZeroOnFailure(t *testing.T) {
	path, _ := doctorFileBus(t)
	doctorEnv(t, path)
	code, out := runDoctorCommand(t)
	if code != 0 || !strings.Contains(out, "ok    cleanup ") || !strings.Contains(out, "file bus "+path+" answers") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
	code, out = runDoctorCommand(t, "--agent", "nobody", "--wait", "1s", "--json")
	if code != 1 || !strings.Contains(out, `"code": "doctor_failed"`) || !strings.Contains(out, `"name": "agent"`) {
		t.Fatalf("doctor --agent = %d:\n%s", code, out)
	}
	if code, _ = runDoctorCommand(t, "--wait", "1s"); code != 2 {
		t.Fatalf("--wait without --agent = %d", code)
	}
}

func TestDoctorCommandHidesPostgresConnectionDetails(t *testing.T) {
	doctorEnv(t, pgbus.ScratchURL(t))
	code, out := runDoctorCommand(t)
	if code != 0 || !strings.Contains(out, "ok    bus         postgres://") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
	if strings.Contains(out, "search_path") || strings.Contains(out, "@") {
		t.Fatalf("the output shows connection details:\n%s", out)
	}
}

func TestDoctorCommandChecksTheTokenAndIdentity(t *testing.T) {
	_, s := doctorFileBus(t)
	srv := httptest.NewServer(&httpbus.Handler{Backend: s, Tokens: map[string]string{"ana": "ana-token", "bo": "bo-token"}})
	t.Cleanup(srv.Close)
	doctorEnv(t, srv.URL)
	for token, want := range map[string]string{
		"ana-token": "ok    identity    acting as ana with a token for ana",
		"wrong":     "FAIL  token       the server refused the token: check MISSION_BUS_TOKEN or ",
		"bo-token":  "FAIL  identity    acting as ana, but the token is for bo",
	} {
		t.Setenv("MISSION_BUS_TOKEN", token)
		code, out := runDoctorCommand(t)
		if !strings.Contains(out, want) || (code == 0) != (token == "ana-token") {
			t.Fatalf("token %s = %d:\n%s", token, code, out)
		}
		if strings.Contains(out, token) {
			t.Fatalf("the output shows the token:\n%s", out)
		}
	}
}
