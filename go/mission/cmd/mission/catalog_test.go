package main

import (
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

type fakeCatalog struct {
	machine string
	common  map[string]string
	root    map[string]string
	gitDir  map[string]string
	branch  map[string]string
	state   map[string]mission.CheckoutState
	holder  map[string]string
	refs    map[string]string
	owners  map[string]string
}

func (f fakeCatalog) Common(cwd string) (string, error) {
	if c, ok := f.common[cwd]; ok {
		return c, nil
	}
	return "", mission.Problem("invalid_repository", "%s is not a git checkout", cwd)
}

func (f fakeCatalog) Branch(cwd string) (string, error) { return f.branch[cwd], nil }

func (f fakeCatalog) State(cwd, branch string) (mission.CheckoutState, error) {
	return f.state[cwd], nil
}

func (f fakeCatalog) Holder(checkout, branch string) (string, error) { return f.holder[branch], nil }

func (f fakeCatalog) Ref(checkout, name string) (string, error) {
	if c, ok := f.refs[name]; ok {
		return c, nil
	}
	return "", mission.Problem("git_error", "rev-parse --verify refs/heads/%s: missing", name)
}

func (f fakeCatalog) ValidBranch(checkout, name string) error { return nil }

func (f fakeCatalog) Checkout(cwd string) (string, string, error) {
	root, ok := f.root[cwd]
	if !ok {
		return "", "", mission.Problem("git_error", "rev-parse --show-toplevel: not a checkout")
	}
	return root, f.gitDir[cwd], nil
}

func (f fakeCatalog) Owner(checkout, branch string) (string, error) { return f.owners[branch], nil }

func (f fakeCatalog) SessionHeader(file string) (mission.SessionHeader, error) {
	return mission.SessionHeader{}, nil
}

func (f fakeCatalog) Machine() string { return f.machine }

func TestCheckBindingKeepsItsPolicyOrder(t *testing.T) {
	s, h := fixture(t)
	r, e := s.load(h)
	must(t, e)
	repo, e := s.Repo.Repo("dotfiles")
	must(t, e)
	binding := repo.Bindings[platform.Machine()]
	cwd := "/checkouts/mission-order"
	f := fakeCatalog{
		machine: platform.Machine(),
		common:  map[string]string{binding: "/repo/.git", cwd: "/other/.git"},
		root:    map[string]string{cwd: cwd},
		gitDir:  map[string]string{cwd: "/repo/.git/worktrees/mission-order"},
	}
	s.Catalog = f
	if _, e := s.checkBinding(r, cwd, "mission/order"); e != nil {
		wantCode(t, e, "wrong_repository")
	}
	f.common[cwd] = "/repo/.git"
	f.root[cwd] = "/checkouts"
	if _, e := s.checkBinding(r, cwd, "mission/order"); e != nil {
		wantCode(t, e, "isolated_worktree_required")
	}
	f.root[cwd] = cwd
	f.gitDir[cwd] = "/repo/.git"
	if _, e := s.checkBinding(r, cwd, "mission/order"); e != nil {
		wantCode(t, e, "isolated_worktree_required")
	}
	f.gitDir[cwd] = "/repo/.git/worktrees/mission-order"
	if _, e := s.checkBinding(r, cwd, ""); e != nil {
		wantCode(t, e, "isolated_worktree_required")
	}
	if _, e := s.checkBinding(r, cwd, "main"); e != nil {
		wantCode(t, e, "isolated_worktree_required")
	}
	if common, e := s.checkBinding(r, cwd, "mission/order"); e != nil || common != "/repo/.git" {
		t.Fatalf("binding = %q %v, want the repository's common directory", common, e)
	}
	other := addMission(t, s, "other-mission")
	_, e = s.mutate(other, func(r *mission.Record) error {
		r.State.Runtime = &mission.RuntimeBinding{Machine: platform.Machine(), Common: "/repo/.git", Cwd: cwd, Branch: "mission/other-mission"}
		return nil
	})
	must(t, e)
	if _, e := s.checkBinding(r, cwd, "mission/order"); e != nil {
		wantCode(t, e, "worktree_busy")
	}
	third := addMission(t, s, "attempt-mission")
	_, e = s.mutate(third, func(r *mission.Record) error {
		r.State.Attempts = []mission.Attempt{{ID: "attempt-other", Status: "running", Cwd: cwd}}
		return nil
	})
	must(t, e)
	if _, e := s.checkBinding(r, cwd, "mission/order"); e != nil {
		wantCode(t, e, "worktree_busy")
	}
}

func TestTheCoreBindsAndRefusesByTheCatalogMachine(t *testing.T) {
	s, h := fixture(t)
	s.Catalog = fakeCatalog{machine: "other-host"}
	c, e := s.claim(h, "", runSpec{Actor: "scout", SessionID: "session-other", Cwd: t.TempDir()})
	must(t, e)
	r, e := s.load(h)
	must(t, e)
	if a := r.State.Attempts[0]; a.ID != c.Attempt.ID || a.Machine != "other-host" {
		t.Fatalf("attempt machine = %q, want other-host", a.Machine)
	}
	second, h2 := fixture(t)
	second.Catalog = fakeCatalog{machine: "other-host"}
	_, e = second.mutate(h2, func(r *mission.Record) error {
		r.State.Runtime = &mission.RuntimeBinding{Machine: "third-host", Cwd: "/checkouts/mission-third", Branch: "mission/third"}
		return nil
	})
	must(t, e)
	if _, e := second.launch(h2, "", ""); e != nil {
		wantCode(t, e, "wrong_machine")
	}
}
