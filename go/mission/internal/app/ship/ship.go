package ship

import (
	"context"
	"os"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/pulls"
)

const hostTimeout = time.Minute

type Branches interface {
	Origin(dir string) string
	Ref(dir, name string) (string, error)
	FirstCommit(dir, base, branch string) (subject, body string, err error)
	PullRequestTemplate(dir, branch string) (string, error)
}

type Publisher interface {
	Publish(dir, branch string) error
}

type Shipper struct {
	Ledger    *ledger.Ledger
	Branches  Branches
	Publisher Publisher
	Pulls     pulls.Host
	Host      git.Host
}

type View struct {
	Handle  string `json:"handle"`
	URL     string `json:"url"`
	Number  int    `json:"number"`
	Already bool   `json:"already,omitempty"`
}

func (s *Shipper) Shipped(r mission.Record) mission.Record {
	if !r.Shippable() || r.State.Runtime.Machine != s.Host.Machine() {
		return r
	}
	ship := s.ship
	if r.State.PullRequestURL() != "" {
		if r.State.Status != mission.StatusMerging {
			return r
		}
		ship = s.push
	}
	next, e := ship(r)
	if e != nil {
		s.Ledger.Log(r, "", e)
	}
	return next
}

func (s *Shipper) Lands(r mission.Record) bool {
	b := r.State.Runtime
	if r.Mission.Kind != "implementation" || b == nil {
		return false
	}
	if b.Machine == s.Host.Machine() {
		return s.Branches.Origin(dir(*b)) != ""
	}
	repo, e := s.Ledger.Repos.Repo(r.Mission.Repo)
	return e == nil && (repo.Remote != "" || repo.GitHubRepo != "")
}

func dir(b mission.RuntimeBinding) string {
	if _, e := os.Stat(b.Cwd); e != nil {
		return b.Common
	}
	return b.Cwd
}

func (s *Shipper) push(r mission.Record) (mission.Record, error) {
	reason := ""
	pushed := s.Publisher.Publish(dir(*r.State.Runtime), r.State.Runtime.Branch)
	if pushed != nil {
		reason = pushed.Error()
	}
	next, e := s.Ledger.Update(r.Handle, func(current *mission.Record) error {
		if current.State.PullRequestURL() == "" || !current.State.Pushed(reason) {
			return mission.ErrNoWrite
		}
		return nil
	})
	if e != nil {
		return r, e
	}
	return next, pushed
}

func (s *Shipper) Open(h string) (View, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return View{}, e
	}
	switch {
	case r.State.PullRequestURL() != "" && !r.State.PullRequestFailed():
		return view(r, true), nil
	case r.State.Status != mission.StatusMerging && r.State.Status != mission.StatusSucceeded:
		return View{}, mission.Problem("not_merging", "%s is %s; its pull request opens when every step is done", h, r.State.Status)
	case !r.Shippable():
		return View{}, mission.Problem("no_branch", "%s has no mission branch to open a pull request from", h)
	case r.State.Runtime.Machine != s.Host.Machine():
		return View{}, mission.Problem("wrong_machine", "the mission branch is on %s; run this there:\n  %s", r.State.Runtime.Machine, mission.PullRequestCommand(h))
	}
	if r.State.PullRequestURL() != "" {
		if r, e = s.push(r); e != nil {
			return View{}, e
		}
		return view(r, true), nil
	}
	if r, e = s.ship(r); e != nil {
		return View{}, e
	}
	if r.State.PullRequestURL() == "" {
		return View{}, mission.Problem("no_branch", "%s has no origin remote or no step commits to open a pull request from", h)
	}
	return view(r, false), nil
}

func view(r mission.Record, already bool) View {
	return View{Handle: r.Handle, URL: r.State.PullRequest.URL, Number: r.State.PullRequest.Number, Already: already}
}

func (s *Shipper) ship(r mission.Record) (mission.Record, error) {
	branch, base := r.State.Runtime.Branch, r.State.Runtime.PullRequestBase()
	dir := dir(*r.State.Runtime)
	origin := s.Branches.Origin(dir)
	if origin == "" {
		return s.nothing(r)
	}
	pull, e := s.open(r, dir, origin, branch, base)
	if e == nil && pull == nil {
		return s.nothing(r)
	}
	saved, saveErr := s.Ledger.Update(r.Handle, func(current *mission.Record) error {
		if current.State.PullRequestURL() != "" {
			return mission.ErrNoWrite
		}
		if e != nil {
			current.State.MissedPullRequest(branch, base, e.Error())
			return nil
		}
		current.State.OpenedPullRequest(mission.PullRequest{URL: pull.URL, Number: pull.Number, Branch: branch, Base: base})
		return nil
	})
	if saveErr != nil {
		return r, saveErr
	}
	return saved, e
}

func (s *Shipper) nothing(r mission.Record) (mission.Record, error) {
	if r.State.Status != mission.StatusMerging {
		return r, nil
	}
	return s.Ledger.Update(r.Handle, func(current *mission.Record) error {
		if current.State.Status != mission.StatusMerging {
			return mission.ErrNoWrite
		}
		return current.MergeDone("there is nothing to merge")
	})
}

func (s *Shipper) open(r mission.Record, dir, origin, branch, base string) (*pulls.Pull, error) {
	commits, e := s.commits(r, dir, branch)
	if e != nil || len(commits) == 0 {
		return nil, e
	}
	if e = s.Publisher.Publish(dir, branch); e != nil {
		return nil, e
	}
	tip, e := s.Branches.Ref(dir, branch)
	if e != nil {
		return nil, e
	}
	template, e := s.Branches.PullRequestTemplate(dir, branch)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostTimeout)
	defer cancel()
	if found, e := s.Pulls.Find(ctx, origin, branch, base, tip); e != nil || found != nil {
		return found, e
	}
	opened, e := s.Pulls.Open(ctx, pulls.Draft{Origin: origin, Head: branch, Base: base, Title: r.Mission.Title, Body: mission.PullRequestBody(r.Mission, commits, template)})
	if e == nil {
		return &opened, nil
	}
	if found, again := s.Pulls.Find(ctx, origin, branch, base, tip); again == nil && found != nil {
		return found, nil
	}
	return nil, e
}

func (s *Shipper) commits(r mission.Record, dir, branch string) ([]mission.StepCommit, error) {
	var out []mission.StepCommit
	for _, st := range r.Mission.Steps {
		base := r.State.Steps[st.ID].Base
		if base == "" {
			continue
		}
		subject, body, e := s.Branches.FirstCommit(dir, base, branch)
		if e != nil {
			return nil, e
		}
		if subject != "" {
			out = append(out, mission.StepCommit{Step: st.ID, Subject: subject, Body: body})
		}
	}
	return out, nil
}
