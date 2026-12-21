package linear

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
	"mission.local/prototype/internal/ports/tracker/ticketmd"
)

type object = map[string]any

const issueURL = "https://linear.app/example/issue/OPS-17/build"

type workspace struct {
	client                              *Tracker
	id, title, description, state, fail string
	labels, comments                    []string
	catalog                             []object
	posted                              map[string]bool
	creates, updates                    int
}

func serveTeam(t *testing.T) *workspace {
	s := &workspace{posted: map[string]bool{}, catalog: []object{{"id": "manual", "name": "Other", "isGroup": false}}}
	s.client = server(t, func(op string, req request, w http.ResponseWriter) {
		v, in := req.Variables, req.Variables.Input
		out := json.NewEncoder(w)
		if s.fail == op {
			out.Encode(object{"errors": []object{{"message": "test-token"}}, "data": object{}})
			return
		}
		var data object
		switch op {
		case "Team":
			if v.Filter["key"]["eq"] != "OPS" {
				t.Errorf("wrong team filter: %v", v.Filter)
			}
			labels := object{"nodes": s.catalog[:1], "pageInfo": object{"hasNextPage": true, "endCursor": "next"}}
			if v.After == "next" {
				labels = object{"nodes": s.catalog[1:], "pageInfo": object{"hasNextPage": false}}
			}
			team := object{"id": "team-id", "states": object{"nodes": []object{{"id": "state/" + v.State}}}, "labels": labels}
			data = object{"teams": object{"nodes": []object{team}}}
		case "Find":
			if v.Team != "team-id" || v.ID == "" || !strings.Contains(req.Query, "includeArchived: true") {
				t.Errorf("wrong issue lookup: %v", req)
			}
			issues := []object{}
			if v.ID == s.id {
				ids := []object{}
				for _, id := range v.Comments {
					if s.posted[id] {
						ids = append(ids, object{"id": id})
					}
				}
				issues = append(issues, object{"id": s.id, "url": issueURL, "description": s.description, "labelIds": s.labels, "comments": object{"nodes": ids}})
			}
			data = object{"team": object{"issues": object{"nodes": issues}}}
		case "Label":
			if in.TeamID != "team-id" || in.Name == "" {
				t.Errorf("invalid label: %+v", in)
			}
			id := in.Name
			l := object{"name": in.Name, "isGroup": in.IsGroup}
			if in.IsGroup {
				if in.GroupType != "multiSelect" || in.ParentID != "" {
					t.Errorf("invalid label group: %+v", in)
				}
			} else {
				id = in.ParentID + "/" + in.Name
				l["parent"] = object{"id": in.ParentID}
				if !slices.ContainsFunc(s.catalog, func(x object) bool { return x["id"] == in.ParentID && x["isGroup"] == true }) {
					t.Errorf("missing parent: %+v", in)
				}
			}
			if slices.ContainsFunc(s.catalog, func(x object) bool { return x["id"] == id }) {
				t.Errorf("duplicate label: %s", id)
			}
			l["id"] = id
			s.catalog = append(s.catalog, l)
			data = object{"issueLabelCreate": object{"success": true, "issueLabel": object{"id": id}}}
		case "Create", "Update":
			if in.ParentID != "" || in.ProjectID != "" {
				t.Error("unexpected parent or project")
			}
			if op == "Create" {
				if in.TeamID != "team-id" || in.ID == "" {
					t.Errorf("invalid issue: %+v", in)
				}
				s.creates++
				s.id, s.title = in.ID, in.Title
				data = object{"issueCreate": object{"success": true, "issue": object{"id": s.id, "url": issueURL}}}
			} else {
				if v.ID != s.id || in.Title != "" {
					t.Error("wrong issue or title replacement")
				}
				s.updates++
				data = object{"issueUpdate": object{"success": true}}
			}
			s.description, s.state, s.labels = in.Description, in.StateID, in.LabelIDs
		case "Comment":
			if in.IssueID != s.id || in.ID == "" || s.posted[in.ID] {
				t.Errorf("wrong issue or duplicate comment: %+v", in)
			}
			s.posted[in.ID] = true
			s.comments = append(s.comments, in.Body)
			data = object{"commentCreate": object{"success": true}}
		default:
			t.Errorf("unexpected operation: %s", op)
		}
		out.Encode(object{"data": data})
	})
	return s
}

func (s *workspace) sync(t *testing.T, r *tracker.Record, e tracker.Event) {
	t.Helper()
	ticket, err := s.client.Sync(*r, e)
	if err != nil {
		t.Fatal(err)
	}
	if ticket == nil || ticket.Tracker != "linear" || ticket.ID != s.id || ticket.URL != issueURL || ticket.BlockHash != mission.Digest([]byte(ticketmd.Body(*r, ""))) {
		t.Fatalf("wrong ticket %+v", ticket)
	}
	r.Ticket = ticket
}

func TestLinearFlow(t *testing.T) {
	s := serveTeam(t)
	r := tracker.Record{Handle: "demo/build", Title: "Build", SpecHash: "sha256:abc", Goal: "Release the build.",
		Labels:      mission.Labels{"group": "tools", "team": "infra", "state": "stale", "retry": "1 of 3"},
		Steps:       []tracker.Step{{ID: "S01", Title: "Compile", Labels: mission.Labels{"role": "trooper", "harness": "pi", "model": "fast", "group": "tools", "extra": "special", "state": "passed"}}},
		Checkpoints: []tracker.Checkpoint{{ID: "C01", After: "S01", Question: "Ship?"}},
	}
	for i, row := range []struct{ kind, state, step, cp, workflow string }{
		{"define", "ready", "pending", "not_reached", "Todo"},
		{"start", "running", "pending", "not_reached", "In Progress"},
		{"claim", "running", "running", "not_reached", "In Progress"},
		{"stop", "stopped", "running", "not_reached", "Todo"},
		{"resume", "running", "running", "not_reached", "In Progress"},
		{"step-failed", "retrying", "failed", "not_reached", "In Progress"},
		{"failed", "failed", "failed", "not_reached", "Canceled"},
		{"retry", "running", "pending", "not_reached", "In Progress"},
		{"canceled", "canceled", "pending", "not_reached", "Canceled"},
		{"retry", "running", "pending", "not_reached", "In Progress"},
		{"claim", "running", "running", "not_reached", "In Progress"},
		{"step-completed", "waiting", "passed", "pending", "In Review"},
		{"checkpoint-decided", "succeeded", "passed", "accepted", "Done"},
		{"succeeded", "succeeded", "passed", "accepted", "Done"},
	} {
		r.State, r.Steps[0].State, r.Checkpoints[0].State = row.state, row.step, row.cp
		e := tracker.Event{ID: strconv.Itoa(i), Kind: row.kind, Step: "S01", Actor: "trooper-build-1", Model: "fast", Harness: "pi", Briefing: "Build result.", Checkpoint: "C01", Decision: "accept", EvidenceHash: "sha256:abc"}
		s.sync(t, &r, e)
		if s.creates != 1 || s.updates != i || !strings.Contains(s.title, r.Title) || s.state != "state/"+row.workflow || s.description != ticketmd.Body(r, "") {
			t.Fatalf("%s: unexpected issue %+v", row.kind, s)
		}
		if len(s.comments) != i+1 || s.comments[i] != ticketmd.Comment(r, e) || s.comments[i] == "" {
			t.Fatalf("%s: comments %v", row.kind, s.comments)
		}
		if strings.Contains(s.description, "[x] **S01") != (row.step == "passed") || strings.Contains(s.description, "[x] **C01") != (row.cp == "accepted") || !strings.Contains(s.description, "special") || !strings.Contains(s.description, "infra") {
			t.Fatalf("%s: %s", row.kind, s.description)
		}
		slices.Sort(s.labels)
		want := []string{"mission:group/tools", "mission:harness/pi", "mission:model/fast", "mission:role/trooper", "mission:state/" + r.State}
		if !slices.Equal(s.labels, want) {
			t.Fatalf("%s: labels %v", row.kind, s.labels)
		}
	}
	if len(s.catalog) != 1+5+4+8 {
		t.Fatalf("unexpected label creation: %v", s.catalog)
	}
}

func TestLinearReplayAndRepair(t *testing.T) {
	s := serveTeam(t)
	s.client.States = map[string]string{"ready": "Queued"}
	r := tracker.Record{Handle: "demo/edit", Title: "Edit", State: "ready", SpecHash: "hash1", Steps: []tracker.Step{{Labels: mission.Labels{"model": "a"}}, {Labels: mission.Labels{"model": "b"}}}}
	e := tracker.Event{ID: "define-1", Kind: "define"}
	fail := func(op string) {
		t.Helper()
		s.fail = op
		if _, err := s.client.Sync(r, e); err == nil || strings.Contains(err.Error(), "test-token") {
			t.Fatalf("%s: expected sanitized failure", op)
		}
		s.fail = ""
	}
	fail("Comment")
	s.sync(t, &r, e)
	if s.creates != 1 || s.state != "state/Queued" || len(s.comments) != 1 || !slices.Contains(s.labels, "mission:model/a") || !slices.Contains(s.labels, "mission:model/b") {
		t.Fatalf("retry after create: %+v", s)
	}
	s.labels = append(s.labels, "manual")
	const before, after = "Notes\r\n\n", "\n\nFooter  "
	s.description = before + strings.Replace(s.description, "spec_hash: hash1", "spec_hash: edited", 1) + after
	r.SpecHash, r.State = "hash2", "running"
	e = tracker.Event{ID: "start-1", Kind: "start"}
	_, _, repair := ticketmd.Render(r, s.description)
	fail("Update")
	s.sync(t, &r, e)
	s.sync(t, &r, e)
	if s.description != before+ticketmd.Body(r, "")+after || !slices.Contains(s.labels, "manual") || len(s.comments) != 3 || repair == "" || s.comments[1] != repair || s.comments[2] != ticketmd.Comment(r, e) {
		t.Fatalf("repair replay: %+v", s)
	}
	s.id = "other-team-issue"
	if _, err := s.client.Sync(r, e); err == nil || s.creates != 1 {
		t.Fatal("recreated missing team issue")
	}
}

func TestLinearIncompleteIssue(t *testing.T) {
	s := serveTeam(t)
	r := tracker.Record{Handle: "demo/test", Title: "Test", State: "ready"}
	s.sync(t, &r, tracker.Event{ID: "define-1", Kind: "define"})
	s.labels = nil
	r.State = "running"
	if _, err := s.client.Sync(r, tracker.Event{ID: "start-1", Kind: "start"}); err == nil || s.updates != 0 || len(s.comments) != 1 {
		t.Fatal("wrote after an incomplete issue read")
	}
}

func TestLinearMissingKey(t *testing.T) {
	client := server(t, func(string, request, http.ResponseWriter) { t.Error("sent request without key") })
	t.Setenv("LINEAR_API_KEY", "")
	if _, err := client.Sync(tracker.Record{Handle: "demo/test", State: "ready"}, tracker.Event{}); err == nil {
		t.Fatal("expected missing credential error")
	}
}

func TestLinearRejectsFailures(t *testing.T) {
	for i, response := range []string{`{"data":{"teams":{"nodes":[]}}}`, `{"data":{"teams":{"nodes":[{"id":"team","states":{"nodes":[]}}]}}}`, `{"errors":[{"message":"test-token"}]}`} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			client := server(t, func(op string, _ request, w http.ResponseWriter) {
				if op != "Team" {
					t.Errorf("unexpected %s", op)
				}
				fmt.Fprint(w, response)
			})
			if _, err := client.Sync(tracker.Record{Handle: "demo/test", State: "ready"}, tracker.Event{}); err == nil || strings.Contains(err.Error(), "test-token") {
				t.Fatal("expected sanitized error")
			}
		})
	}
}

func TestAuthorizationKeepsPersonalKeysAndBearsOAuthTokens(t *testing.T) {
	for key, want := range map[string]string{"lin_api_x": "lin_api_x", "lin_oauth_y": "Bearer lin_oauth_y", "Bearer z": "Bearer z"} {
		if got := Authorization(key); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
}
