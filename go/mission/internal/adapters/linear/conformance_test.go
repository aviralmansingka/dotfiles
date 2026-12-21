package linear

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/ports/tracker/trackertest"
)

type request struct {
	Query     string
	Variables struct {
		Filter                 map[string]map[string]string
		State, Team, ID, After string
		Comments               []string
		Input                  struct {
			ID, TeamID, StateID, Title, Description, IssueID, Body string
			Name, GroupType, ParentID, ProjectID                   string
			IsGroup                                                bool
			LabelIDs                                               []string
		}
	}
}

func server(t *testing.T, respond func(string, request, http.ResponseWriter)) *Tracker {
	t.Helper()
	t.Setenv("LINEAR_API_KEY", "test-token")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" || r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("invalid GraphQL request or authorization")
			w.WriteHeader(400)
			return
		}
		fields := strings.FieldsFunc(req.Query, func(r rune) bool { return r == '(' || r == ' ' || r == '\n' })
		if len(fields) < 2 {
			t.Errorf("missing operation: %s", req.Query)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		respond(fields[1], req, w)
	}))
	t.Cleanup(s.Close)
	return &Tracker{Team: "OPS", BaseURL: s.URL + "/graphql"}
}

func TestLinearConformance(t *testing.T) {
	store, err := vaultfs.Open(t.TempDir(), vaultfs.WithLockDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddRepo("dotfiles", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/define.json")
	if err != nil {
		t.Fatal(err)
	}
	var tape []struct {
		Operation string
		Response  json.RawMessage
	}
	if err := json.Unmarshal(data, &tape); err != nil {
		t.Fatal(err)
	}
	client := server(t, func(op string, req request, w http.ResponseWriter) {
		if len(tape) == 0 || tape[0].Operation != op {
			t.Errorf("unexpected operation %s", op)
			w.WriteHeader(400)
			return
		}
		if op == "Create" {
			for _, label := range []string{"team.area", "infra", "tools", "qa", "custom/flag", "custom/size", "a=b"} {
				if !strings.Contains(req.Variables.Input.Description, label) {
					t.Errorf("missing label %s", label)
				}
			}
		}
		w.Write(tape[0].Response)
		tape = tape[1:]
	})
	client.Reader = store
	trackertest.Run(t, client, store.Create)
	if len(tape) != 0 {
		t.Fatalf("missing operation %s", tape[0].Operation)
	}
}
