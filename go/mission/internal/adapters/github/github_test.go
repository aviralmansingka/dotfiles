package github

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
	"mission.local/prototype/internal/ports/tracker/ticketmd"
)

type issueServer struct {
	client                 *Tracker
	title, body, state     string
	labels, comments       []string
	colors                 map[string]string
	creates, patches       int
	failComment, failPatch bool
}

func serveIssues(t *testing.T) *issueServer {
	t.Helper()
	s := &issueServer{colors: map[string]string{}}
	s.client = recorded(t, func(request string, w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Name, Color, Title, Body, State string
			Labels                          []string
		}
		if r.Method != "GET" {
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
		}
		out := json.NewEncoder(w)
		issue := func() map[string]any {
			labels := []map[string]string{}
			for _, name := range s.labels {
				labels = append(labels, map[string]string{"name": name})
			}
			return map[string]any{"number": 17, "html_url": "https://github.com/example/demo/issues/17", "title": s.title, "body": s.body, "state": s.state, "labels": labels, "comments": len(s.comments)}
		}
		switch request {
		case "GET /issues":
			if r.URL.Query().Get("state") != "all" || r.URL.Query().Get("labels") != "mission" {
				t.Errorf("unfiltered issues: %s", r.URL)
			}
			if s.creates == 0 {
				out.Encode([]any{})
			} else {
				out.Encode([]any{issue()})
			}
		case "GET /labels":
			labels := []map[string]string{}
			for name := range s.colors {
				labels = append(labels, map[string]string{"name": name})
			}
			out.Encode(labels)
		case "POST /labels":
			if _, ok := s.colors[payload.Name]; ok || len(payload.Color) != 6 {
				t.Errorf("duplicate or invalid label: %s %s", payload.Name, payload.Color)
			}
			s.colors[payload.Name] = payload.Color
			w.WriteHeader(201)
			out.Encode(payload)
		case "GET /issues/17":
			out.Encode(issue())
		case "POST /issues", "PATCH /issues/17":
			if r.Method == "POST" {
				s.creates++
				s.title, s.state = payload.Title, "open"
				w.WriteHeader(201)
			} else {
				s.patches++
				if s.failPatch {
					http.Error(w, "unavailable", 503)
					return
				}
				if payload.Title != "" {
					t.Error("replaced issue title")
				}
				if payload.State != "" {
					s.state = payload.State
				}
			}
			if payload.Body != "" {
				s.body = payload.Body
			}
			if payload.Labels != nil {
				s.labels = payload.Labels
			}
			for _, name := range s.labels {
				if s.colors[name] == "" {
					t.Errorf("undefined label %s", name)
				}
			}
			out.Encode(issue())
		case "GET /issues/17/comments":
			var comments []map[string]string
			for _, body := range s.comments {
				comments = append(comments, map[string]string{"body": body})
			}
			out.Encode(comments)
		case "POST /issues/17/comments":
			if s.failComment {
				http.Error(w, "unavailable", 503)
				return
			}
			s.comments = append(s.comments, payload.Body)
			w.WriteHeader(201)
			out.Encode(map[string]int{"id": len(s.comments)})
		default:
			t.Errorf("unexpected request %s", request)
			w.WriteHeader(404)
		}
	})
	return s
}

func (s *issueServer) sync(t *testing.T, r *tracker.Record, e tracker.Event) {
	t.Helper()
	ticket, err := s.client.Sync(*r, e)
	if err != nil {
		t.Fatal(err)
	}
	if ticket == nil || ticket.Tracker != "github" || ticket.ID != "17" || ticket.URL != "https://github.com/example/demo/issues/17" || ticket.BlockHash != mission.Digest([]byte(ticketmd.Body(*r, ""))) {
		t.Fatalf("%s: wrong ticket %+v", e.Kind, ticket)
	}
	r.Ticket = ticket
}

func TestGitHubFlow(t *testing.T) {
	s := serveIssues(t)
	r := tracker.Record{Handle: "demo/build", Title: "Build", SpecHash: "sha256:abc", Goal: "Release the build.",
		Labels:      mission.Labels{"group": "tools", "team": "infra", "state": "stale", "retry": "1 of 3"},
		Steps:       []tracker.Step{{ID: "S01", Title: "Compile", Labels: mission.Labels{"role": "trooper", "harness": "pi", "model": "fast", "group": "tools", "extra": "special", "state": "passed"}}},
		Checkpoints: []tracker.Checkpoint{{ID: "C01", After: "S01", Question: "Ship?"}},
	}
	for i, row := range []struct{ kind, state, step, cp, issue string }{
		{"define", "ready", "pending", "not_reached", "open"},
		{"start", "running", "pending", "not_reached", "open"},
		{"claim", "running", "running", "not_reached", "open"},
		{"stop", "stopped", "running", "not_reached", "open"},
		{"resume", "running", "running", "not_reached", "open"},
		{"step-failed", "retrying", "failed", "not_reached", "open"},
		{"failed", "failed", "failed", "not_reached", "closed"},
		{"retry", "running", "pending", "not_reached", "open"},
		{"canceled", "canceled", "pending", "not_reached", "closed"},
		{"retry", "running", "pending", "not_reached", "open"},
		{"claim", "running", "running", "not_reached", "open"},
		{"step-completed", "waiting", "passed", "pending", "open"},
		{"checkpoint-decided", "succeeded", "passed", "accepted", "closed"},
		{"succeeded", "succeeded", "passed", "accepted", "closed"},
	} {
		r.State, r.Steps[0].State, r.Checkpoints[0].State = row.state, row.step, row.cp
		e := tracker.Event{Kind: row.kind, Step: "S01", Actor: "trooper-build-1", Model: "fast", Harness: "pi", Briefing: "Build result.", Checkpoint: "C01", Decision: "accept", EvidenceHash: "sha256:abc"}
		s.sync(t, &r, e)
		if s.creates != 1 || s.patches != i || !strings.Contains(s.title, r.Title) || s.state != row.issue || s.body != ticketmd.Body(r, "") {
			t.Fatalf("%s: unexpected issue %+v", row.kind, s)
		}
		if len(s.comments) != i+1 || s.comments[i] != ticketmd.Comment(r, e) || s.comments[i] == "" {
			t.Fatalf("%s: comments %v", row.kind, s.comments)
		}
		if strings.Contains(s.body, "[x] **S01") != (row.step == "passed") || strings.Contains(s.body, "[x] **C01") != (row.cp == "accepted") || !strings.Contains(s.body, "special") || !strings.Contains(s.body, "infra") {
			t.Fatalf("%s: %s", row.kind, s.body)
		}
		slices.Sort(s.labels)
		want := []string{"group:tools", "harness:pi", "mission", "model:fast", "role:trooper", "state:" + r.State}
		if !slices.Equal(s.labels, want) || s.colors["state:"+r.State] != s.colors["state:ready"] {
			t.Fatalf("%s: labels %v, colors %v", row.kind, s.labels, s.colors)
		}
	}
	colors := map[string]bool{}
	for _, name := range s.labels {
		colors[s.colors[name]] = true
	}
	if len(colors) != len(s.labels) || len(s.colors) != 13 {
		t.Fatalf("unexpected label creation: %v", s.colors)
	}
}

func TestGitHubHandEdits(t *testing.T) {
	s := serveIssues(t)
	r := tracker.Record{Handle: "demo/edit", Title: "Edit", State: "ready", SpecHash: "hash1"}
	s.sync(t, &r, tracker.Event{Kind: "define"})
	const before, after = "Notes\r\n\n", "\n\nFooter  "
	s.body = before + s.body + after
	r.SpecHash = "hash2"
	s.sync(t, &r, tracker.Event{Kind: "update"})
	if len(s.comments) != 1 || s.body != before+ticketmd.Body(r, "")+after {
		t.Fatalf("spec change: %+v", s)
	}
	s.body = strings.Replace(s.body, "spec_hash: hash2", "spec_hash: other", 1)
	s.sync(t, &r, tracker.Event{Kind: "update"})
	if s.body != before+ticketmd.Body(r, "")+after || len(s.comments) != 2 || !strings.Contains(s.comments[1], "Restored the mission block") {
		t.Fatalf("hash repair: %+v", s)
	}
	s.body = "Keep this text."
	r.State = "running"
	s.sync(t, &r, tracker.Event{Kind: "start"})
	if s.body != "Keep this text.\n\n"+ticketmd.Body(r, "") || len(s.comments) != 4 || !strings.Contains(s.comments[2], "Restored the mission block") || !strings.Contains(s.comments[3], "Mission started") {
		t.Fatalf("deleted block: %+v", s)
	}
}

func TestGitHubRetryAfterCreate(t *testing.T) {
	s := serveIssues(t)
	r := tracker.Record{Handle: "demo/retry", Title: "Backfill", State: "failed", SpecHash: "hash"}
	e := tracker.Event{Kind: "failed", ID: "event-1"}
	s.failComment = true
	if _, err := s.client.Sync(r, e); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("want comment failure, got %v", err)
	}
	s.failComment = false
	s.sync(t, &r, e)
	if s.creates != 1 || s.state != "closed" || len(s.comments) != 1 {
		t.Fatalf("retry: %+v", s)
	}
}

func TestGitHubRepairReplay(t *testing.T) {
	s := serveIssues(t)
	r := tracker.Record{Handle: "demo/replay", Title: "Replay", State: "running", SpecHash: "abc"}
	s.sync(t, &r, tracker.Event{ID: "define-1", Kind: "define"})
	s.body = "Keep my notes."
	s.colors["manual"] = "abcdef"
	s.labels = append(s.labels, "manual")
	e := tracker.Event{ID: "claim-1", Kind: "claim", Step: "S01"}
	s.failComment = true
	if _, err := s.client.Sync(r, e); err == nil {
		t.Fatal("expected comment failure")
	}
	s.failComment, s.failPatch = false, true
	if _, err := s.client.Sync(r, e); err == nil {
		t.Fatal("expected patch failure")
	}
	s.failPatch = false
	s.sync(t, &r, e)
	s.sync(t, &r, e)
	if len(s.comments) != 3 || !strings.Contains(s.comments[1], "Restored") || !strings.Contains(s.comments[2], "S01 claimed") || !slices.Contains(s.labels, "manual") {
		t.Fatalf("replay lost a repair or repeated an event: %+v", s)
	}
}
