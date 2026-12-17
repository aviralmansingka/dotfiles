package bus

import (
	"context"
	"regexp"
	"strings"
	"time"
)

const (
	UnfurlGitHub  = "github"
	UnfurlLinear  = "linear"
	UnfurlSlack   = "slack"
	UnfurlGeneric = "generic"
	UnfurlImage   = "image"
	UnfurlNone    = "none"
)

const MaxUnfurls = 3

type Unfurl struct {
	URL         string        `json:"url"`
	Kind        string        `json:"kind"`
	Site        string        `json:"site,omitempty"`
	Title       string        `json:"title,omitempty"`
	Description string        `json:"description,omitempty"`
	State       string        `json:"state,omitempty"`
	Author      string        `json:"author,omitempty"`
	Fields      []UnfurlField `json:"fields,omitempty"`
	FetchedAt   time.Time     `json:"fetched_at"`
}

type UnfurlField struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (u Unfurl) Field(k string) string {
	for _, f := range u.Fields {
		if f.Key == k {
			return f.Value
		}
	}
	return ""
}

type UnfurlCache interface {
	CachedUnfurl(ctx context.Context, url string) (Unfurl, error)
	SaveUnfurl(ctx context.Context, u Unfurl) error
}

type Blobs interface {
	SaveBlob(ctx context.Context, data []byte) (string, error)
	BlobPath(sha string) string
}

type UnfurlHider interface {
	HideUnfurls(ctx context.Context, actor string, id int64) error
	HiddenUnfurls(ctx context.Context, ids []int64) (map[int64]bool, error)
}

var urlRe = regexp.MustCompile("https?://[^\\s<>()\\[\\]`\"']+")

func URLs(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range urlRe.FindAllString(text, -1) {
		u = strings.TrimRight(u, ".,;:!?*_~")
		if seen[u] || len(u) <= len("https://x") {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) == MaxUnfurls {
			break
		}
	}
	return out
}
