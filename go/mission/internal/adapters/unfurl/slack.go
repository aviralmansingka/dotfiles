package unfurl

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

var slackPath = regexp.MustCompile(`^/archives/([A-Z0-9]+)/p(\d{7,})$`)

func slackRef(raw string) (channel, ts string, ok bool) {
	p, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(p.Host, ".slack.com") {
		return "", "", false
	}
	m := slackPath.FindStringSubmatch(p.Path)
	if m == nil {
		return "", "", false
	}
	digits := m[2]
	return m[1], digits[:len(digits)-6] + "." + digits[len(digits)-6:], true
}

func (r *Resolver) slackCard(ctx context.Context, raw string) (bus.Unfurl, bool) {
	ch, ts, ok := slackRef(raw)
	if !ok || r.Slack == nil {
		return bus.Unfurl{}, false
	}
	link, err := r.Slack.SlackLinkByTS(ctx, ch, ts)
	if err != nil {
		return bus.Unfurl{}, false
	}
	msgs, err := r.Slack.Read(ctx, bus.ReadFilter{After: link.Message - 1, Limit: 1})
	if err != nil || len(msgs) == 0 || msgs[0].ID != link.Message {
		return bus.Unfurl{}, false
	}
	msg := msgs[0]
	title, rest, _ := strings.Cut(strings.TrimSpace(msg.Text), "\n")
	return bus.Unfurl{URL: raw, Kind: bus.UnfurlSlack, Site: "Slack · #" + msg.Channel, Title: oneLine(title),
		Description: oneLine(rest), Author: msg.Author, FetchedAt: msg.CreatedAt,
		Fields: []bus.UnfurlField{{Key: "message", Value: strconv.FormatInt(msg.ID, 10)}}}, true
}
