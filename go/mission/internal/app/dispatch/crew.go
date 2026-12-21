package dispatch

import (
	"cmp"
	"fmt"
	"os"
	"regexp"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type Wake struct {
	Harness     string
	Model       string
	Cwd         string
	Session     string
	Machine     string
	Unavailable string
}

type Crew interface {
	Latest(actor string) (Wake, bool, error)
	Machine() string
}

var crewProfile = regexp.MustCompile(`^((trooper|scout|judge)-.+-[0-9]+|captain-.+)$`)

func IsCrew(actor string) bool {
	_, profile, _ := strings.Cut(actor, "/")
	return crewProfile.MatchString(profile)
}

type LedgerCrew struct {
	Worktree *claims.Worktree
}

func (c LedgerCrew) Machine() string { return c.Worktree.Host.Machine() }

func (c LedgerCrew) Latest(actor string) (Wake, bool, error) {
	_, profile, _ := strings.Cut(actor, "/")
	if !crewProfile.MatchString(profile) {
		return Wake{}, false, nil
	}
	records, err := c.Worktree.Ledger.Records.List()
	if err != nil {
		return Wake{}, false, err
	}
	var latest *mission.Attempt
	var owner mission.Record
	for _, r := range records {
		if strings.HasPrefix(profile, "captain-") {
			if ledger.CaptainName(r) == profile {
				return c.captain(r), true, nil
			}
			continue
		}
		for i := range r.State.Attempts {
			a := &r.State.Attempts[i]
			if a.Agent == profile && (latest == nil || a.Started > latest.Started) {
				latest, owner = a, r
			}
		}
	}
	if latest == nil {
		return Wake{}, false, nil
	}
	w := Wake{Harness: cmp.Or(latest.Harness, "pi"), Model: latest.Model, Cwd: latest.Cwd, Session: latest.SessionID, Machine: latest.Machine}
	w.Unavailable = gone(owner, w.Cwd)
	return w, true, nil
}

func (c LedgerCrew) captain(r mission.Record) Wake {
	w := Wake{Harness: "pi", Model: r.Mission.Labels["captain_model"]}
	if n := len(r.State.Sorties); n > 0 {
		so := r.State.Sorties[n-1]
		w.Session, w.Machine = so.Session, so.Machine
	}
	if rt := r.State.Runtime; rt != nil {
		w.Cwd, w.Machine = rt.Cwd, cmp.Or(w.Machine, rt.Machine)
	} else if repo, err := c.Worktree.Repos.Repo(r.Mission.Repo); err != nil {
		w.Unavailable = err.Error()
	} else if w.Cwd, err = c.Worktree.CheckoutDir(repo, ""); err != nil {
		w.Unavailable = err.Error()
	}
	w.Machine = cmp.Or(w.Machine, c.Machine())
	if w.Unavailable == "" {
		w.Unavailable = gone(r, w.Cwd)
	}
	return w
}

func gone(r mission.Record, cwd string) string {
	if cwd == "" {
		return fmt.Sprintf("mission %s recorded no worktree for it", r.Handle)
	}
	if info, err := os.Stat(cwd); err == nil && info.IsDir() {
		return ""
	}
	return fmt.Sprintf("its worktree %s no longer exists (mission %s is %s)", cwd, r.Handle, cmp.Or(string(r.State.Status), "closed"))
}
