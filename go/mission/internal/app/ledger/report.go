package ledger

import (
	"context"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type ReportedPost struct {
	ID     int64
	Author string
	Event  string
	Detail string
}

func reported(r mission.Record, p ledgerPost, posts []ledgerPost) (event, detail string) {
	switch {
	case p.event == checkpointNoticeEvent:
		cp := checkpointNamed(r.Mission, p.checkpoint)
		return bus.ReportCheckpoint, cp.ID + ": " + cp.Question
	case p.event == pullRequestEvent:
		return bus.ReportPullRequest, ""
	case p.event == pullRequestFailedEvent:
		return bus.ReportPullRequestFailed, r.State.PullRequest.Error + "\n\nRetry with `" + mission.PullRequestCommand(r.Handle) + "`."
	case p.step != "":
		return "", ""
	case p.event == string(mission.StatusSucceeded):
		return bus.ReportSucceeded, ""
	case p.event == string(mission.StatusFailed):
		for _, run := range posts {
			if run.event == "failed" && run.step != "" {
				detail = strings.TrimSpace(run.step + ": " + run.text)
			}
		}
		return bus.ReportFailed, detail
	}
	return "", ""
}

func (s *Ledger) Report(ctx context.Context, b bus.Store, r mission.Record, p ReportedPost) error {
	reports, ok := b.(bus.Reporter)
	if !ok {
		return nil
	}
	commander, e := Actor(bus.CommanderProfile)
	if e != nil {
		return e
	}
	var projects []mission.Project
	if s.Projects != nil {
		if projects, e = s.Projects(); e != nil {
			return e
		}
	}
	_, e = reports.QueueReport(ctx, bus.ReportInput{
		Commander: commander, Sender: p.Author, Message: p.ID, Event: p.Event,
		Project: mission.ProjectName(projects, r.Mission.Repo, r.Facets()), Mission: r.Handle,
		Title: r.Mission.Title, Goal: TrimNote(r.Mission.Goal), PullRequest: r.State.PullRequestURL(), Detail: TrimNote(p.Detail),
	})
	return e
}
