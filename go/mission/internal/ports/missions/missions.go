package missions

import (
	"context"
	"errors"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

var ErrNoLogin = errors.New("no tracker login here")

type Doc struct {
	Handle     string          `json:"handle"`
	MissionID  string          `json:"mission_id"`
	Repo       string          `json:"repo"`
	Spec       string          `json:"spec"`
	Body       string          `json:"body"`
	Definition string          `json:"definition_hash"`
	State      string          `json:"state"`
	Status     string          `json:"status"`
	Revision   int             `json:"revision"`
	Ticket     *mission.Ticket `json:"ticket,omitempty"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

type Filter struct {
	Repo string `json:"repo,omitempty"`
	Open bool   `json:"open,omitempty"`
}

type JournalEntry struct {
	Revision int       `json:"revision"`
	Base     int       `json:"base_revision"`
	Writer   string    `json:"writer"`
	Result   string    `json:"result"`
	At       time.Time `json:"at"`
}

const (
	Saved   = "saved"
	Refused = "refused"
)

type Outbound struct {
	Handle   string              `json:"handle"`
	Seq      int64               `json:"seq"`
	Event    mission.PendingSync `json:"event"`
	BaseSpec string              `json:"base_spec_hash,omitempty"`
	Tries    int                 `json:"tries"`
	NextAt   time.Time           `json:"next_at"`
	Error    string              `json:"error,omitempty"`
}

type Missions interface {
	CreateMission(ctx context.Context, d Doc, out []Outbound) error
	Mission(ctx context.Context, handle string) (Doc, error)
	Missions(ctx context.Context, f Filter) ([]Doc, error)
	SaveMission(ctx context.Context, d Doc, base int, writer string, out []Outbound) (Doc, error)
	MissionJournal(ctx context.Context, handle string) ([]JournalEntry, error)
}

type Outbox interface {
	ClaimOutbox(ctx context.Context, limit int, lease time.Duration) ([]Outbound, error)
	AckOutbox(ctx context.Context, handle, id string, ticket *mission.Ticket) error
	RetryOutbox(ctx context.Context, handle, id string, at time.Time, cause string) error
	Outbox(ctx context.Context, handle string) ([]Outbound, error)
}

type Projects interface {
	MissionProjects(ctx context.Context) ([]mission.Project, error)
	PutMissionProject(ctx context.Context, p mission.Project) error
	DeleteMissionProject(ctx context.Context, name string) error
}

type TrackerTickets interface {
	TrackerTickets(ctx context.Context, finished bool) ([]mission.TrackerTicket, error)
}

type Trackers interface {
	TrackerProjects
	TrackerTickets
}

type TrackerProjects interface {
	TrackerProjects(ctx context.Context) ([]mission.TrackerProject, error)
}

type Repos interface {
	MissionRepo(ctx context.Context, slug string) (mission.Repo, error)
	MissionRepos(ctx context.Context) ([]mission.Repo, error)
	PutMissionRepo(ctx context.Context, r mission.Repo) (mission.Repo, error)
}
