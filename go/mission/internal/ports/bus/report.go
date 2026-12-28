package bus

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	ReportSucceeded         = "succeeded"
	ReportFailed            = "failed"
	ReportPullRequest       = "pull-request"
	ReportPullRequestFailed = "pull-request-failed"
	ReportCheckpoint        = "checkpoint-reached"
	ReportQuestion          = "question"
	ReportCaptainLost       = "captain-lost"
)

const (
	ReportWaiting = "waiting"
	ReportHanded  = "handed"
	ReportFiled   = "filed"
)

const (
	KindReport  = "report"
	LabelReport = "mission.report"
	ReportHold  = time.Minute
)

type ReportInput struct {
	Commander   string `json:"commander"`
	Sender      string `json:"sender"`
	Message     int64  `json:"message"`
	Event       string `json:"event"`
	Project     string `json:"project"`
	Mission     string `json:"mission"`
	Title       string `json:"title,omitempty"`
	Goal        string `json:"goal,omitempty"`
	PullRequest string `json:"pull_request,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

type ReportEvent struct {
	ReportInput
	ID   int64   `json:"id"`
	Post Message `json:"post"`
}

type Report struct {
	ID        int64         `json:"id"`
	Commander string        `json:"commander"`
	Project   string        `json:"project"`
	State     string        `json:"state"`
	Posted    int64         `json:"posted,omitempty"`
	Events    []ReportEvent `json:"events"`
}

type ReportRef struct {
	Event   string
	Mission string
	Message int64
}

type Reporter interface {
	QueueReport(ctx context.Context, in ReportInput) (bool, error)
	OpenReport(ctx context.Context, commander string, id int64) (Report, error)
	HandReport(ctx context.Context, commander string, id int64, until time.Time) error
	FileReport(ctx context.Context, commander string, id int64, text string) (PostResult, error)
}

func CheckReport(in ReportInput, m Message) error {
	switch in.Event {
	case ReportSucceeded, ReportFailed, ReportPullRequest, ReportPullRequestFailed, ReportCheckpoint, ReportQuestion, ReportCaptainLost:
	default:
		return fmt.Errorf("%w: %q is not an event the commander reports", ErrInvalid, in.Event)
	}
	if in.Project == "" || in.Mission == "" {
		return fmt.Errorf("%w: a report names its project and mission", ErrInvalid)
	}
	if err := ValidChannel("m/" + in.Mission); err != nil {
		return err
	}
	user, _, agent := strings.Cut(m.Author, "/")
	if !agent || m.Author != in.Sender || in.Commander != CommanderOf(user) {
		return fmt.Errorf("%w: message #%d is not an event for %s", ErrForbidden, m.ID, in.Commander)
	}
	return nil
}

func ReportedEvents(m Message) []ReportRef {
	var out []ReportRef
	if m.Labels["kind"] != KindReport {
		return nil
	}
	for n := 1; ; n++ {
		f := strings.Fields(m.Labels[LabelReport+"."+strconv.Itoa(n)])
		if len(f) != 3 {
			return out
		}
		id, _ := strconv.ParseInt(f[2], 10, 64)
		out = append(out, ReportRef{Event: f[0], Mission: f[1], Message: id})
	}
}

func ReportPost(r Report, text string) PostInput {
	labels := map[string]string{"kind": KindReport, LabelReport: strconv.FormatInt(r.ID, 10)}
	for i, e := range r.Events {
		labels[LabelReport+"."+strconv.Itoa(i+1)] = fmt.Sprintf("%s %s %d", e.Event, e.Mission, e.Message)
	}
	if text = strings.TrimSpace(text); text == "" {
		text = plainReport(r)
	}
	return PostInput{
		Channel:        CommanderChat(r.Project),
		Author:         r.Commander,
		Text:           text + "\n\n" + reportLinks(r, text),
		Labels:         labels,
		Reserved:       true,
		IdempotencyKey: "report/" + strconv.FormatInt(r.ID, 10),
	}
}

func plainReport(r Report) string {
	var lines []string
	for _, e := range r.Events {
		lines = append(lines, e.Plain())
	}
	return strings.Join(lines, "\n\n")
}

func (e ReportEvent) Plain() string {
	text := "**" + e.Mission + "** "
	switch e.Event {
	case ReportSucceeded:
		text += "finished."
	case ReportFailed:
		text += "failed and has no tries left."
	case ReportPullRequest:
		text += "has its pull request open."
	case ReportPullRequestFailed:
		text += "finished, but its pull request did not open."
	case ReportCheckpoint:
		text += "needs your review."
	case ReportQuestion:
		text += "asks:"
	case ReportCaptainLost:
		text += "lost its captain, and no step moves until it is back."
	}
	return strings.TrimSpace(text + " " + e.Detail)
}

func reportLinks(r Report, text string) string {
	var lines, order []string
	about := map[string][]string{}
	for _, e := range r.Events {
		if e.Event == ReportQuestion {
			lines = append(lines, reportOptions(e.Post)...)
		}
		if about[e.Mission] == nil {
			order = append(order, e.Mission)
		}
		link := "#" + strconv.FormatInt(e.Message, 10)
		if e.Post.Channel != "m/"+e.Mission {
			link += " in " + e.Post.Channel
		}
		about[e.Mission] = append(about[e.Mission], link)
	}
	for _, h := range order {
		line := "m/" + h + " " + strings.Join(about[h], " ")
		for _, e := range r.Events {
			if e.Mission == h && e.PullRequest != "" && !strings.Contains(line+text, e.PullRequest) {
				line += " · " + e.PullRequest
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func reportOptions(m Message) []string {
	opts, multi := DecisionOptions(m)
	var lines []string
	for i, o := range opts {
		line := strconv.Itoa(i+1) + ". " + o.Label
		if o.Detail != "" {
			line += ": " + o.Detail
		}
		if o.Recommended {
			line += " (recommended)"
		}
		lines = append(lines, line)
	}
	if multi {
		lines = append(lines, "Pick one or more.")
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	return lines
}
