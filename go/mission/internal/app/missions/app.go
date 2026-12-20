package missions

import (
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/proc"
	"mission.local/prototype/internal/ports/tracker"
)

type Records interface {
	mission.Reader
	Update(handle, writer string, fn func(*mission.Record) error) (mission.Record, error)
	UpdatePending(handle, writer string, fn func(*mission.Record) error) (mission.Record, error)
	CreateQueued(mission.Mission, []mission.PendingSync) (mission.Record, error)
}

type Repos interface {
	Repo(slug string) (mission.Repo, error)
	Repos() ([]mission.Repo, error)
	AddRepo(slug, checkout, remote string, settings ...mission.TrackerSettings) (mission.Repo, error)
}

type Files interface {
	VaultPath() string
	Dir(handle string) (string, error)
	Path(parts ...string) (string, error)
	Artifacts(claim mission.Claim) string
	Write(path string, data []byte) error
}

type Definitions interface {
	EditPath(handle string) (string, error)
	WriteDefinition(handle string, data []byte) error
}

type Format interface {
	Markdown(v any, body string) ([]byte, error)
	ParseMarkdown(data []byte, v any) (string, error)
}

type Outbox interface {
	Flush(handle string, send func(mission.Record, mission.PendingSync) (*mission.Ticket, error)) error
}

type Checkouts interface {
	Common(cwd string) (string, error)
	Checkout(cwd string) (root, gitDir string, err error)
	Branch(cwd string) (string, error)
	State(cwd, branch string) (mission.CheckoutState, error)
}

type Refs interface {
	Ref(checkout, name string) (string, error)
	ValidBranch(checkout, name string) error
	Owner(checkout, branch string) (string, error)
	Holder(checkout, branch string) (string, error)
}

type Changes interface {
	CommitsSince(cwd, since string) (string, error)
	Uncommitted(cwd string) (string, error)
}

type Host interface {
	Machine() string
}

type Identity interface {
	UserName() (string, error)
}

type Sessions interface {
	SessionHeader(file string) (mission.SessionHeader, error)
}

type Worktrees interface {
	CreateBranch(checkout, branch, base string) error
	MarkOwner(checkout, branch, owner string) error
	Ensure(checkout, cwd, branch string) error
}

type Branches interface {
	Cut(cwd, branch, base string) error
	Switch(cwd, branch string) error
	ResetStep(cwd, branch, base string) error
	SquashStep(cwd, branch, into, base, tip, title, body string) error
	DeleteBranch(cwd, branch string) error
}

type Rex interface {
	Call(method string, args map[string]any) (map[string]any, error)
}

type Heartbeats interface {
	Beat(run string, at time.Time) error
	LastBeat(run string) (time.Time, bool, error)
}

type App struct {
	Records     Records
	Repos       Repos
	Files       Files
	Definitions Definitions
	Format      Format
	Outbox      Outbox
	Checkouts   Checkouts
	Refs        Refs
	Changes     Changes
	Host        Host
	Identity    Identity
	Sessions    Sessions
	Worktrees   Worktrees
	Branches    Branches
	Mirror      tracker.Mirror
	Tracker     func(mission.Repo) tracker.Mirror
	preparing   bool
	Checks      mission.Checker
	Beats       Heartbeats
	Rex         Rex
	Procs       proc.Starter
	Bus         func() (bus.Store, error)
	Exe         string
	Terminal    bool
	BeatEvery   time.Duration
	Version     func() string
	Writer      string
}

func (s *App) Load(handle string) (mission.Record, error) {
	r, e := s.Records.Read(handle)
	if e != nil {
		return r, e
	}
	if e = checkRecord(r); e != nil {
		return r, e
	}
	return r, nil
}

func (s *App) list() ([]mission.Record, error) {
	recs, e := s.Records.List()
	if e != nil {
		return nil, e
	}
	for _, r := range recs {
		if e = checkRecord(r); e != nil {
			return nil, e
		}
	}
	return recs, nil
}

func (s *App) Update(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.updateProjected(handle, false, func(r *mission.Record) error {
		if e := checkRecord(*r); e != nil {
			return e
		}
		return fn(r)
	})
}

func (s *App) updateThroughEdit(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.updateProjected(handle, true, fn)
}

func (s App) updateProjected(handle string, pending bool, fn func(*mission.Record) error) (mission.Record, error) {
	update := s.Records.Update
	if pending {
		update = s.Records.UpdatePending
	}
	var posts []ledgerPost
	var events []mission.PendingSync
	var editing bool
	r, e := update(handle, s.Writer, func(r *mission.Record) error {
		if err := s.selectTracker(r.Mission.Repo); err != nil {
			return err
		}
		before := snapshotLedger(*r)
		hash, definition := r.State.SpecHash, r.DefinitionHash
		if e := fn(r); e != nil {
			return e
		}
		for id, ss := range r.State.Steps {
			if ss.ThreadID == 0 {
				ss.ThreadID = before.steps[id].ThreadID
				r.State.Steps[id] = ss
			}
		}
		posts = before.posts(*r)
		editing = pending || definition != r.DefinitionHash
		events = s.trackerEvents(*r, posts, hash != r.State.SpecHash, before.decisions)
		if s.Mirror != nil && len(events) != 0 {
			if r.State.Ticket == nil && len(r.State.Outbox) == 0 {
				for _, step := range r.Mission.Steps {
					if ss := before.steps[step.ID]; ss.Status == "passed" && r.State.Steps[step.ID].Status == "passed" {
						r.State.Outbox = append(r.State.Outbox, mission.PendingSync{ID: r.Mission.ID + "/backfill/" + step.ID, Kind: "backfill", Step: step.ID, Attempt: ss.Attempt})
					}
				}
			}
			r.State.Outbox = append(r.State.Outbox, events...)
		}
		return nil
	})
	if committedProjection(e) {
		s.projectLedger(&r, posts)
		if len(events) != 0 && !editing {
			s.syncTracker(&r)
		}
	}
	return r, e
}

func checkRecord(r mission.Record) error {
	if e := mission.Validate(r.Mission); e != nil {
		return e
	}
	repo, slug, ok := strings.Cut(r.Handle, "/")
	if !ok || r.Mission.Repo != repo || r.Mission.Slug != slug {
		return mission.Problem("identity_mismatch", "mission metadata does not match its directory")
	}
	if r.State.Mission != r.Mission.ID {
		return mission.Problem("identity_mismatch", "state belongs to another mission")
	}
	return nil
}
