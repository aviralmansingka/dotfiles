package unfurl

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/mrkdwn"
)

const SlackTokenEnv = "MISSION_SLACK_BOT_TOKEN"

var slackPath = regexp.MustCompile(`^/archives/([A-Z0-9]+)/p(\d{7,})$`)

func slackRef(raw string) (channel, ts, thread string, ok bool) {
	p, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(p.Host, ".slack.com") {
		return "", "", "", false
	}
	m := slackPath.FindStringSubmatch(p.Path)
	if m == nil {
		return "", "", "", false
	}
	digits := m[2]
	return m[1], digits[:len(digits)-6] + "." + digits[len(digits)-6:], p.Query().Get("thread_ts"), true
}

func (r *Resolver) slackCard(ctx context.Context, raw string) (bus.Unfurl, bool) {
	ch, ts, _, ok := slackRef(raw)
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

type slackError string

func (e slackError) Error() string { return "slack: " + string(e) }

type slackMessage struct {
	User     string `json:"user"`
	Username string `json:"username"`
	Text     string `json:"text"`
	TS       string `json:"ts"`
	Files    []struct {
		Name string `json:"name"`
	} `json:"files"`
}

type slackReply struct {
	OK       bool           `json:"ok"`
	Error    string         `json:"error"`
	Messages []slackMessage `json:"messages"`
	Channel  struct {
		Name string `json:"name"`
	} `json:"channel"`
	User struct {
		RealName string `json:"real_name"`
		Profile  struct {
			DisplayName string `json:"display_name"`
		} `json:"profile"`
	} `json:"user"`
}

func (r *Resolver) slackAPI(ctx context.Context, method string, q url.Values) (slackReply, error) {
	var rep slackReply
	h := map[string]string{"Authorization": "Bearer " + r.Getenv(SlackTokenEnv)}
	if err := r.getJSON(ctx, "GET", "https://slack.com/api/"+method+"?"+q.Encode(), nil, h, &rep); err != nil {
		return rep, err
	}
	if !rep.OK {
		return rep, slackError(rep.Error)
	}
	return rep, nil
}

func (r *Resolver) slackMessage(ctx context.Context, channel, ts, thread string) (*slackMessage, error) {
	at := url.Values{"channel": {channel}, "latest": {ts}, "oldest": {ts}, "inclusive": {"true"}, "limit": {"1"}}
	var calls []func() (slackReply, error)
	if thread != "" && thread != ts {
		at.Set("ts", thread)
		calls = append(calls, func() (slackReply, error) { return r.slackAPI(ctx, "conversations.replies", at) })
	} else {
		calls = append(calls,
			func() (slackReply, error) { return r.slackAPI(ctx, "conversations.history", at) },
			func() (slackReply, error) {
				return r.slackAPI(ctx, "conversations.replies", url.Values{"channel": {channel}, "ts": {ts}, "limit": {"1"}})
			})
	}
	for _, call := range calls {
		rep, err := call()
		if err != nil {
			return nil, err
		}
		for _, m := range rep.Messages {
			if m.TS == ts {
				return &m, nil
			}
		}
	}
	return nil, slackError("message_not_found")
}

func (r *Resolver) slackNames(ctx context.Context) mrkdwn.Names {
	seen := map[string]string{}
	return func(id string) string {
		if name, ok := seen[id]; ok {
			return name
		}
		var name string
		if strings.IndexAny(id, "UW") == 0 {
			if rep, err := r.slackAPI(ctx, "users.info", url.Values{"user": {id}}); err == nil {
				name = rep.User.Profile.DisplayName
				if name == "" {
					name = rep.User.RealName
				}
			}
		} else if rep, err := r.slackAPI(ctx, "conversations.info", url.Values{"channel": {id}}); err == nil {
			name = rep.Channel.Name
		}
		seen[id] = name
		return name
	}
}

func (r *Resolver) slackFetch(ctx context.Context, raw, channel, ts, thread string) (bus.Unfurl, error) {
	m, err := r.slackMessage(ctx, channel, ts, thread)
	if _, refused := err.(slackError); refused {
		return bus.Unfurl{URL: raw, Kind: bus.UnfurlSlack, Site: "Slack", Title: "Slack message",
			Description: "Mission's Slack app can't read this channel; invite it to preview the message.",
			Fields:      []bus.UnfurlField{{Key: "error", Value: string(err.(slackError))}}}, nil
	}
	if err != nil {
		return bus.Unfurl{}, err
	}
	names := r.slackNames(ctx)
	u := bus.Unfurl{URL: raw, Kind: bus.UnfurlSlack, Site: "Slack", Author: m.Username}
	if name := names(channel); name != "" {
		u.Site += " · #" + name
	}
	if u.Author == "" {
		u.Author = names(m.User)
	}
	text := strings.TrimSpace(mrkdwn.ToBus(m.Text, nil, names))
	if text == "" {
		var files []string
		for _, f := range m.Files {
			files = append(files, f.Name)
		}
		text = strings.Join(files, ", ")
	}
	title, rest, _ := strings.Cut(text, "\n")
	u.Title, u.Description = oneLine(title), oneLine(rest)
	return u, nil
}
