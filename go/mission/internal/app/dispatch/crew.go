package dispatch

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/domain/mission"
)

type Wake struct {
	Harness     string
	Model       string
	Cwd         string
	Session     string
	Machine     string
	Unavailable string
	Judging     bool
}

type Room struct {
	Cwd     string
	Session string
	Note    string
	Model   string
	Leave   func()
}

type Crew interface {
	Latest(actor string) (Wake, bool, error)
	Enter(actor, session, step string, w Wake) (Room, error)
	Machine() string
	Home(channel string) (string, error)
}

type Panes interface {
	Wake(actor string, w Wake) error
}

var crewProfile = regexp.MustCompile(`^((trooper|scout|judge)-.+-[0-9]+|captain-.+)$`)

func IsCrew(actor string) bool {
	_, profile, _ := strings.Cut(actor, "/")
	return crewProfile.MatchString(profile)
}

type LedgerCrew struct {
	Worktree *claims.Worktree
	Agents   *runs.Agents
	mu       sync.Mutex
	rooms    map[string]int
}

func (c *LedgerCrew) Machine() string { return c.Worktree.Host.Machine() }

func (c *LedgerCrew) Home(channel string) (string, error) {
	handle, ok := strings.CutPrefix(channel, "m/")
	if !ok {
		r, chat, err := c.Agents.Seats.Chatting(channel)
		if !chat || err != nil {
			return "", err
		}
		return c.Worktree.Home(r)
	}
	r, err := c.Worktree.Ledger.Load(handle)
	var problem *mission.DomainError
	if errors.As(err, &problem) {
		r = mission.Record{}
		r.Mission.Repo, _, _ = strings.Cut(handle, "/")
	} else if err != nil {
		return "", err
	}
	return c.Worktree.Home(r)
}

func (c *LedgerCrew) Latest(actor string) (Wake, bool, error) {
	_, profile, _ := strings.Cut(actor, "/")
	if !crewProfile.MatchString(profile) {
		return Wake{}, false, nil
	}
	records, err := c.Worktree.Ledger.Records.List()
	if err != nil {
		return Wake{}, false, err
	}
	if strings.HasPrefix(profile, "captain-") {
		for _, r := range records {
			if ledger.CaptainName(r) == profile {
				return c.captain(r), true, nil
			}
		}
		return Wake{}, false, nil
	}
	owner, latest := latestAttempt(records, profile)
	if latest == nil {
		r, ok := judged(records, profile)
		if !ok {
			return Wake{}, false, nil
		}
		w := c.captain(r)
		w.Model, w.Session, w.Judging = "", "", true
		return w, true, nil
	}
	w := Wake{Harness: cmp.Or(latest.Harness, "pi"), Model: latest.RunModel(), Cwd: latest.Cwd, Session: latest.SessionID, Machine: latest.Machine}
	w.Unavailable = gone(owner, w.Cwd)
	return w, true, nil
}

func latestAttempt(records []mission.Record, profile string) (owner mission.Record, latest *mission.Attempt) {
	for _, r := range records {
		for i := range r.State.Attempts {
			a := &r.State.Attempts[i]
			if a.Agent == profile && (latest == nil || a.Started > latest.Started) {
				latest, owner = a, r
			}
		}
	}
	return owner, latest
}

func (c *LedgerCrew) Enter(actor, session, step string, w Wake) (Room, error) {
	room := Room{Cwd: w.Cwd, Session: session, Leave: func() {}}
	records, err := c.Worktree.Ledger.Records.List()
	if err != nil {
		return room, err
	}
	_, profile, _ := strings.Cut(actor, "/")
	r, a := latestAttempt(records, profile)
	if a == nil {
		if r, ok := judged(records, profile); ok {
			return c.bench(r, step, room)
		}
		return room, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := a.Cwd + "\x00" + a.Step
	cwd, moved, err := c.Agents.Isolate(r, *a, session, c.rooms[key] > 0 || runs.Shared(c.Agents.Seats, r, *a))
	if err != nil {
		return room, err
	}
	room.Cwd, room.Session = cwd, moved
	if cwd == a.Cwd {
		return room, nil
	}
	room.Note = runs.CopyNote(cwd, a.Step)
	if c.rooms == nil {
		c.rooms = map[string]int{}
	}
	c.rooms[key]++
	room.Leave = func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.rooms[key]--; c.rooms[key] == 0 {
			delete(c.rooms, key)
			if !runs.Shared(c.Agents.Seats, r, *a) {
				_, _ = c.Agents.Copies.DropIfClean(cwd)
			}
		}
	}
	return room, nil
}

func judged(records []mission.Record, profile string) (mission.Record, bool) {
	var found mission.Record
	if role, err := mission.RoleOf(profile); err != nil || role != mission.RoleJudge {
		return found, false
	}
	slug := profile[len("judge-"):strings.LastIndex(profile, "-")]
	for _, r := range records {
		if r.Mission.Slug == slug && (found.Handle == "" || found.State.Status.Finished() && !r.State.Status.Finished()) {
			found = r
		}
	}
	return found, found.Handle != ""
}

func (c *LedgerCrew) bench(r mission.Record, step string, room Room) (Room, error) {
	if _, err := r.Mission.StepIndex(step); err != nil {
		step = ""
	}
	var last *mission.Attempt
	for i := range r.State.Attempts {
		if a := &r.State.Attempts[i]; step == "" || a.Step == step {
			last = a
		}
	}
	if last != nil {
		step = last.Step
	}
	step = cmp.Or(step, r.State.Current)
	i, err := r.Mission.StepIndex(step)
	if err != nil {
		return room, err
	}
	st := r.Mission.Steps[i]
	room.Model = st.Labels[mission.JudgeModelLabel]
	var b strings.Builder
	fmt.Fprintf(&b, "You judge %s (%s) of %s, independently of whoever did the work. Edit no file and commit nothing.\n", st.ID, st.Title, r.Handle)
	if st.Acceptance != "" {
		fmt.Fprintf(&b, "Acceptance: %s\n", st.Acceptance)
	}
	fmt.Fprintf(&b, "Checks: %s\n", strings.Join(mission.StepChecks(st), ", "))
	if last == nil {
		room.Note = b.String() + "The step has no attempt yet."
		return room, nil
	}
	if gone(r, last.Cwd) == "" && cmp.Or(last.Machine, c.Machine()) == c.Machine() {
		room.Cwd = last.Cwd
	}
	artifact, err := c.Worktree.Files.Path(r.Mission.Repo, r.Mission.Slug, last.Artifact)
	if err != nil {
		return room, err
	}
	fmt.Fprintf(&b, "Attempt %s is %s; its result is %s.\n", last.ID, last.Status, artifact)
	b.WriteString("When you are asked for a verdict, start with `Verdict: pass` or `Verdict: fail`, then the reasons and what you checked.")
	room.Note = b.String()
	return room, nil
}

func (c *LedgerCrew) Wake(actor string, w Wake) error {
	_, profile, _ := strings.Cut(actor, "/")
	records, err := c.Worktree.Ledger.Records.List()
	if err != nil {
		return err
	}
	_, a := latestAttempt(records, profile)
	c.mu.Lock()
	defer c.mu.Unlock()
	return runs.Waker{Agents: c.Agents}.Wake(profile, w.Cwd, a != nil && c.rooms[a.Cwd+"\x00"+a.Step] > 0)
}

func (c *LedgerCrew) captain(r mission.Record) Wake {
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
	if w.Machine == "" {
		home, err := c.Worktree.Home(r)
		if err != nil {
			w.Unavailable = err.Error()
		}
		w.Machine = home
	}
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
