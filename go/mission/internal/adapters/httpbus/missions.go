package httpbus

import (
	"context"
	"fmt"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

var (
	_ missions.Missions = (*Client)(nil)
	_ missions.Outbox   = (*Client)(nil)
	_ missions.Repos    = (*Client)(nil)
	_ missions.Projects = (*Client)(nil)
	_ missions.Trackers = (*Client)(nil)
)

const missionCallLimit = 16 << 20

func callLimit(name string) int64 {
	if strings.HasPrefix(name, "mission_") {
		return missionCallLimit
	}
	return 1 << 20
}

type missionCreateArgs struct {
	Doc missions.Doc        `json:"doc"`
	Out []missions.Outbound `json:"out,omitempty"`
}

type missionSaveArgs struct {
	Doc    missions.Doc        `json:"doc"`
	Base   int                 `json:"base"`
	Writer string              `json:"writer"`
	Out    []missions.Outbound `json:"out,omitempty"`
}

type handleArgs struct {
	Handle string `json:"handle"`
}

type outboxClaimArgs struct {
	Limit int           `json:"limit"`
	Lease time.Duration `json:"lease"`
}

type outboxAckArgs struct {
	Handle string          `json:"handle"`
	ID     string          `json:"id"`
	Ticket *mission.Ticket `json:"ticket,omitempty"`
}

type outboxRetryArgs struct {
	Handle string    `json:"handle"`
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Cause  string    `json:"cause"`
}

type ticketsArgs struct {
	Finished bool `json:"finished"`
}

type nameArgs struct {
	Name string `json:"name"`
}

type slugArgs struct {
	Slug string `json:"slug"`
}

func missionMethods() map[string]method {
	return map[string]method{
		"mission_create": call(false, func(ctx context.Context, h *Handler, p string, a missionCreateArgs) (any, error) {
			return nil, h.Backend.CreateMission(ctx, a.Doc, a.Out)
		}),
		"mission_read": call(false, func(ctx context.Context, h *Handler, p string, a handleArgs) (any, error) {
			return h.Backend.Mission(ctx, a.Handle)
		}),
		"mission_list": call(false, func(ctx context.Context, h *Handler, p string, f missions.Filter) (any, error) {
			return h.Backend.Missions(ctx, f)
		}),
		"mission_save": call(false, func(ctx context.Context, h *Handler, p string, a missionSaveArgs) (any, error) {
			return h.Backend.SaveMission(ctx, a.Doc, a.Base, a.Writer, a.Out)
		}),
		"mission_journal": call(false, func(ctx context.Context, h *Handler, p string, a handleArgs) (any, error) {
			return h.Backend.MissionJournal(ctx, a.Handle)
		}),
		"mission_outbox_claim": call(true, func(ctx context.Context, h *Handler, p string, a outboxClaimArgs) (any, error) {
			return h.Backend.ClaimOutbox(ctx, a.Limit, a.Lease)
		}),
		"mission_outbox_ack": call(false, func(ctx context.Context, h *Handler, p string, a outboxAckArgs) (any, error) {
			return nil, h.Backend.AckOutbox(ctx, a.Handle, a.ID, a.Ticket)
		}),
		"mission_outbox_retry": call(false, func(ctx context.Context, h *Handler, p string, a outboxRetryArgs) (any, error) {
			return nil, h.Backend.RetryOutbox(ctx, a.Handle, a.ID, a.At, a.Cause)
		}),
		"mission_outbox": call(false, func(ctx context.Context, h *Handler, p string, a handleArgs) (any, error) {
			return h.Backend.Outbox(ctx, a.Handle)
		}),
		"mission_repo": call(false, func(ctx context.Context, h *Handler, p string, a slugArgs) (any, error) {
			return h.Backend.MissionRepo(ctx, a.Slug)
		}),
		"mission_repos": call(false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			return h.Backend.MissionRepos(ctx)
		}),
		"mission_repo_put": call(false, func(ctx context.Context, h *Handler, p string, r mission.Repo) (any, error) {
			return h.Backend.PutMissionRepo(ctx, r)
		}),
		"mission_projects": call(false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			return h.Backend.MissionProjects(ctx)
		}),
		"mission_tracker_projects": call(false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			if h.Trackers == nil {
				return nil, fmt.Errorf("%w: this bus server reads no trackers", bus.ErrInvalid)
			}
			return h.Trackers.TrackerProjects(ctx)
		}),
		"mission_tracker_tickets": call(false, func(ctx context.Context, h *Handler, p string, a ticketsArgs) (any, error) {
			if h.Trackers == nil {
				return nil, fmt.Errorf("%w: this bus server reads no trackers", bus.ErrInvalid)
			}
			return h.Trackers.TrackerTickets(ctx, a.Finished)
		}),
		"mission_project_put": call(false, func(ctx context.Context, h *Handler, p string, pr mission.Project) (any, error) {
			return nil, h.Backend.PutMissionProject(ctx, pr)
		}),
		"mission_project_delete": call(false, func(ctx context.Context, h *Handler, p string, a nameArgs) (any, error) {
			return nil, h.Backend.DeleteMissionProject(ctx, a.Name)
		}),
	}
}

func (c *Client) CreateMission(ctx context.Context, d missions.Doc, out []missions.Outbound) error {
	return c.call(ctx, "mission_create", missionCreateArgs{Doc: d, Out: out}, nil)
}

func (c *Client) Mission(ctx context.Context, handle string) (missions.Doc, error) {
	return get[missions.Doc](c, ctx, "mission_read", handleArgs{Handle: handle})
}

func (c *Client) Missions(ctx context.Context, f missions.Filter) ([]missions.Doc, error) {
	return get[[]missions.Doc](c, ctx, "mission_list", f)
}

func (c *Client) SaveMission(ctx context.Context, d missions.Doc, base int, writer string, out []missions.Outbound) (missions.Doc, error) {
	return get[missions.Doc](c, ctx, "mission_save", missionSaveArgs{Doc: d, Base: base, Writer: writer, Out: out})
}

func (c *Client) MissionJournal(ctx context.Context, handle string) ([]missions.JournalEntry, error) {
	return get[[]missions.JournalEntry](c, ctx, "mission_journal", handleArgs{Handle: handle})
}

func (c *Client) ClaimOutbox(ctx context.Context, limit int, lease time.Duration) ([]missions.Outbound, error) {
	return get[[]missions.Outbound](c, ctx, "mission_outbox_claim", outboxClaimArgs{Limit: limit, Lease: lease})
}

func (c *Client) AckOutbox(ctx context.Context, handle, id string, ticket *mission.Ticket) error {
	return c.call(ctx, "mission_outbox_ack", outboxAckArgs{Handle: handle, ID: id, Ticket: ticket}, nil)
}

func (c *Client) RetryOutbox(ctx context.Context, handle, id string, at time.Time, cause string) error {
	return c.call(ctx, "mission_outbox_retry", outboxRetryArgs{Handle: handle, ID: id, At: at, Cause: cause}, nil)
}

func (c *Client) Outbox(ctx context.Context, handle string) ([]missions.Outbound, error) {
	return get[[]missions.Outbound](c, ctx, "mission_outbox", handleArgs{Handle: handle})
}

func (c *Client) MissionRepo(ctx context.Context, slug string) (mission.Repo, error) {
	return get[mission.Repo](c, ctx, "mission_repo", slugArgs{Slug: slug})
}

func (c *Client) MissionRepos(ctx context.Context) ([]mission.Repo, error) {
	return get[[]mission.Repo](c, ctx, "mission_repos", struct{}{})
}

func (c *Client) PutMissionRepo(ctx context.Context, r mission.Repo) (mission.Repo, error) {
	return get[mission.Repo](c, ctx, "mission_repo_put", r)
}

func (c *Client) MissionProjects(ctx context.Context) ([]mission.Project, error) {
	return get[[]mission.Project](c, ctx, "mission_projects", struct{}{})
}

func (c *Client) TrackerProjects(ctx context.Context) ([]mission.TrackerProject, error) {
	return get[[]mission.TrackerProject](c, ctx, "mission_tracker_projects", struct{}{})
}

func (c *Client) TrackerTickets(ctx context.Context, finished bool) ([]mission.TrackerTicket, error) {
	return get[[]mission.TrackerTicket](c, ctx, "mission_tracker_tickets", ticketsArgs{Finished: finished})
}

func (c *Client) PutMissionProject(ctx context.Context, p mission.Project) error {
	return c.call(ctx, "mission_project_put", p, nil)
}

func (c *Client) DeleteMissionProject(ctx context.Context, name string) error {
	return c.call(ctx, "mission_project_delete", nameArgs{Name: name}, nil)
}
