package ghpulls

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/pulls"
)

type CLI struct{}

type pull struct {
	URL    string `json:"html_url"`
	Number int    `json:"number"`
	State  string `json:"state"`
	Head   struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

func repository(origin string) (owner, name string, err error) {
	path := strings.TrimSuffix(strings.TrimRight(origin, "/"), ".git")
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == ':' })
	if len(parts) < 2 {
		return "", "", mission.Problem("pull_request_failed", "origin %s does not name a GitHub repository", origin)
	}
	return parts[len(parts)-2], parts[len(parts)-1], nil
}

func api(ctx context.Context, payload, result any, args ...string) error {
	cmd := exec.CommandContext(ctx, "gh", append([]string{"api"}, args...)...)
	cmd.WaitDelay = time.Second
	if payload != nil {
		b, e := json.Marshal(payload)
		if e != nil {
			return e
		}
		cmd.Stdin = bytes.NewReader(b)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if e := cmd.Run(); e != nil {
		var body struct {
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(stdout.Bytes(), &body)
		reason := cmp.Or(strings.TrimSpace(stderr.String()), e.Error())
		for _, detail := range body.Errors {
			if detail.Message != "" && !strings.Contains(reason, detail.Message) {
				reason += ": " + detail.Message
			}
		}
		return mission.Problem("pull_request_failed", "gh api: %s", reason)
	}
	return json.Unmarshal(stdout.Bytes(), result)
}

func (CLI) Find(ctx context.Context, origin, head, base, tip string) (*pulls.Pull, error) {
	owner, name, e := repository(origin)
	if e != nil {
		return nil, e
	}
	query := url.Values{"head": {owner + ":" + head}, "base": {base}, "state": {"all"}, "per_page": {"100"}}
	var found []pull
	if e := api(ctx, nil, &found, "repos/"+owner+"/"+name+"/pulls?"+query.Encode()); e != nil {
		return nil, e
	}
	var same *pulls.Pull
	for _, p := range found {
		if p.State == "open" {
			return &pulls.Pull{URL: p.URL, Number: p.Number}, nil
		}
		if same == nil && p.Head.SHA == tip {
			same = &pulls.Pull{URL: p.URL, Number: p.Number}
		}
	}
	return same, nil
}

func (CLI) Open(ctx context.Context, d pulls.Draft) (pulls.Pull, error) {
	owner, name, e := repository(d.Origin)
	if e != nil {
		return pulls.Pull{}, e
	}
	var made pull
	payload := map[string]string{"head": d.Head, "base": d.Base, "title": d.Title, "body": d.Body}
	if e := api(ctx, payload, &made, "--method", "POST", "repos/"+owner+"/"+name+"/pulls", "--input", "-"); e != nil {
		return pulls.Pull{}, e
	}
	if made.URL == "" {
		return pulls.Pull{}, mission.Problem("pull_request_failed", "gh api returned no pull request URL")
	}
	return pulls.Pull{URL: made.URL, Number: made.Number}, nil
}
