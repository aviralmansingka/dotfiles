package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
)

type ticketReplay struct {
	t                 *testing.T
	responses         map[string]string
	body, id          string
	comments, states  []string
	creates, requests int
}

func replayTickets(t *testing.T, backend string) *ticketReplay {
	t.Helper()
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("LINEAR_API_KEY", "test-token")
	p := &ticketReplay{t: t, responses: map[string]string{}}
	if backend != "vault" {
		data, err := os.ReadFile("../../internal/adapters/" + backend + "/testdata/define.json")
		must(t, err)
		var tape []struct {
			Request, Operation string
			Response           json.RawMessage
		}
		must(t, json.Unmarshal(data, &tape))
		for _, entry := range tape {
			p.responses[entry.Request+entry.Operation] = string(entry.Response)
		}
	}
	orig := http.DefaultTransport
	http.DefaultTransport = p
	t.Cleanup(func() { http.DefaultTransport = orig })
	return p
}

func (p *ticketReplay) RoundTrip(req *http.Request) (*http.Response, error) {
	p.requests++
	var payload struct {
		Body      string
		Query     string
		Variables struct {
			Filter struct{ Key struct{ Eq string } }
			State  string
			Input  struct{ ID, Description, Body string }
		}
	}
	if req.Body != nil && req.Body != http.NoBody {
		defer req.Body.Close()
		must(p.t, json.NewDecoder(req.Body).Decode(&payload))
	}
	key := req.Method + " " + strings.TrimPrefix(req.URL.Path, "/repos/example/demo")
	if req.URL.Host == "api.linear.app" {
		key, _, _ = strings.Cut(strings.Fields(payload.Query)[1], "(")
	} else if req.URL.Host != "api.github.com" {
		p.t.Fatalf("unexpected destination %s", req.URL)
	}
	response := p.responses[key]
	v := payload.Variables
	switch key {
	case "Team":
		if v.Filter.Key.Eq != "OPS" {
			p.t.Fatalf("wrong team: %+v", v.Filter)
		}
		p.states = append(p.states, v.State)
	case "Create", "POST /issues":
		p.creates++
		p.id, p.body = v.Input.ID, v.Input.Description+payload.Body
	case "GET /issues/17":
		response = fmt.Sprintf(`{"number":17,"html_url":"https://github.com/example/demo/issues/17","body":%q}`, p.body)
	case "Find":
		if p.id != "" {
			response = fmt.Sprintf(`{"data":{"team":{"issues":{"nodes":[{"id":%q,"url":"https://linear.app/example/issue/OPS-17/test-tracker","description":%q,"labelIds":[],"comments":{"nodes":[]}}]}}}}`, p.id, p.body)
		}
	case "Update", "PATCH /issues/17":
		p.body = v.Input.Description + payload.Body
		response = `{"data":{"issueUpdate":{"success":true}}}`
	case "Comment", "POST /issues/17/comments":
		p.comments = append(p.comments, v.Input.Body+payload.Body)
	}
	if response == "" {
		p.t.Fatalf("unexpected tracker request %s", key)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
}

func setTracker(t *testing.T, s *missions.App, checkout string, flags ...string) error {
	t.Helper()
	_, err := cli(t, s, append([]string{"repo", "add", "dotfiles", "--checkout", checkout}, flags...)...)
	return err
}

func TestTrackerSoloFlow(t *testing.T) {
	for _, flags := range [][]string{{"vault"}, {"github", "--github-repo", "example/demo"}, {"linear", "--linear-team", "OPS", "--linear-state", "ready=Queued", "--linear-state", "succeeded=Shipped"}} {
		t.Run(flags[0], func(t *testing.T) {
			p := replayTickets(t, flags[0])
			s, checkout, brief := soloFixture(t)
			must(t, setTracker(t, s, checkout, append([]string{"--tracker"}, flags...)...))
			must(t, setTracker(t, s, checkout))
			s, err := openApp(t, s.Files.VaultPath())
			must(t, err)
			h := "dotfiles/tracker-test"
			_, err = cli(t, s, "define", h, "--file", brief)
			must(t, err)
			result := testBrief(t, successBrief)
			complete := func(step string) error {
				_, err := cli(t, s, "complete", h, step, "--brief", result, "--actor", "owner")
				return err
			}
			must(t, complete("S01"))
			before := p.requests
			wantCode(t, complete("S02"), "checks_failed")
			if before != p.requests {
				t.Fatal("sent a tracker request before required checks passed")
			}
			must(t, os.WriteFile(filepath.Join(checkout, "built"), []byte("ok"), 0600))
			must(t, complete("S02"))
			_, err = cli(t, s, "accept", h, "C01", "--note", "Ship it")
			must(t, err)
			st := load(t, s, h).State
			if st.Status != "succeeded" || len(st.Outbox) != 0 {
				t.Fatalf("status %s queue %+v", st.Status, st.Outbox)
			}
			if flags[0] == "vault" {
				if st.Ticket != nil || p.requests != 0 {
					t.Fatal("vault has a ticket")
				}
				return
			}
			if p.creates != 1 || st.Ticket == nil || st.Ticket.Tracker != flags[0] || st.Ticket.URL == "" || !strings.Contains(p.body, "**succeeded**") || strings.Count(p.body, "- [x]") != 3 {
				t.Fatalf("ticket %+v, creates %d: %s", st.Ticket, p.creates, p.body)
			}
			for _, marker := range []string{"Mission defined", "S01 completed", "S02 completed", "C01: accept", "Mission succeeded"} {
				if strings.Count(strings.Join(p.comments, "\n"), marker) != 1 {
					t.Errorf("expected one %q in %v", marker, p.comments)
				}
			}
			if flags[0] == "linear" && (!slices.Contains(p.states, "Queued") || !slices.Contains(p.states, "In Review") || !slices.Contains(p.states, "Shipped")) {
				t.Fatalf("workflow states %v", p.states)
			}
			rows, err := cli(t, s, "steps", h, "--state", "passed")
			must(t, err)
			for _, human := range []bool{true, false} {
				var out bytes.Buffer
				emitTo(&out, rows, nil, human)
				if !strings.Contains(out.String(), st.Ticket.URL) {
					t.Errorf("missing ticket link: %s", out.String())
				}
			}
		})
	}
}

func TestTrackerBackfill(t *testing.T) {
	p := replayTickets(t, "github")
	s, checkout, _ := soloFixture(t)
	h := "dotfiles/solo"
	_, err := cli(t, s, "complete", h, "S01", "--brief", testBrief(t, successBrief), "--actor", "owner")
	must(t, err)
	must(t, setTracker(t, s, checkout, "--tracker", "github", "--github-repo", "example/demo"))
	_, err = cli(t, s, "steps", h)
	must(t, err)
	if p.requests != 0 {
		t.Fatal("registration or read sent a request")
	}
	for range 2 {
		s, err = openApp(t, s.Files.VaultPath())
		must(t, err)
		r, err := s.Update(h, func(r *mission.Record) error { r.State.Question += "?"; return nil })
		must(t, err)
		if r.State.Ticket == nil || len(r.State.Outbox) != 0 || p.creates != 1 || len(p.comments) != 1 || !strings.Contains(p.comments[0], "Summarize the patch.") || !strings.Contains(p.body, "[x] **S01") || !strings.Contains(p.body, "[ ] **S02") {
			t.Fatalf("ticket %+v, %d creates, comments %v, body %s", r.State.Ticket, p.creates, p.comments, p.body)
		}
	}
}

func TestTrackerSwitchRefused(t *testing.T) {
	replayTickets(t, "github")
	s, checkout, brief := soloFixture(t)
	must(t, setTracker(t, s, checkout, "--tracker", "github", "--github-repo", "example/demo"))
	for _, h := range []string{"dotfiles/one", "dotfiles/two"} {
		_, err := cli(t, s, "define", h, "--file", brief)
		must(t, err)
	}
	for _, flags := range [][]string{{"--tracker", "vault"}, {"--tracker", "linear", "--linear-team", "OPS"}, {"--tracker", "github", "--github-repo", "other/demo"}} {
		err := setTracker(t, s, checkout, flags...)
		wantCode(t, err, "tracker_in_use")
		if !strings.Contains(err.Error(), "dotfiles/one") || !strings.Contains(err.Error(), "dotfiles/two") || strings.Contains(err.Error(), "dotfiles/solo") {
			t.Fatalf("wrong missions: %v", err)
		}
	}
	must(t, setTracker(t, s, checkout, "--tracker", "github", "--github-repo", "example/demo"))
}

func TestTrackerOptions(t *testing.T) {
	s, checkout, _ := soloFixture(t)
	for _, flags := range [][]string{{"--tracker", "other"}, {"--tracker", "github"}, {"--tracker", "github", "--github-repo", "a/.."}, {"--tracker", "linear"}, {"--tracker", "linear", "--linear-team", "OPS", "--linear-state", "typo=Done"}, {"--tracker", "vault", "--linear-team", "OPS"}} {
		wantCode(t, setTracker(t, s, checkout, flags...), "usage")
	}
	_, err := parseArgs([]string{"claim", "--tracker", "github"})
	wantCode(t, err, "usage")
}
