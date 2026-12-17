package unfurl

import (
	"bytes"
	"cmp"
	"context"
	"net/url"
	"strings"

	"golang.org/x/net/html"

	"mission.local/prototype/internal/ports/bus"
)

type page struct {
	meta   map[string]string
	title  string
	oembed string
}

func parsePage(data []byte) page {
	pg := page{meta: map[string]string{}}
	z := html.NewTokenizer(bytes.NewReader(data))
	inTitle := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return pg
		case html.TextToken:
			if inTitle && pg.title == "" {
				pg.title = oneLine(string(z.Text()))
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "title":
				inTitle = false
			case "head":
				return pg
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			attrs := map[string]string{}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				attrs[strings.ToLower(string(k))] = string(v)
			}
			switch string(name) {
			case "title":
				inTitle = true
			case "meta":
				key := strings.ToLower(attrs["property"])
				if key == "" {
					key = strings.ToLower(attrs["name"])
				}
				if c, ok := attrs["content"]; ok && key != "" {
					if _, seen := pg.meta[key]; !seen {
						pg.meta[key] = oneLine(c)
					}
				}
			case "link":
				if strings.EqualFold(attrs["rel"], "alternate") && strings.EqualFold(attrs["type"], "application/json+oembed") {
					pg.oembed = attrs["href"]
				}
			case "body":
				return pg
			}
		}
	}
}

func (pg page) first(keys ...string) string {
	for _, k := range keys {
		if v := pg.meta[k]; v != "" {
			return v
		}
	}
	return ""
}

type oembed struct {
	Title        string `json:"title"`
	AuthorName   string `json:"author_name"`
	ProviderName string `json:"provider_name"`
}

func (r *Resolver) generic(ctx context.Context, raw string, p *url.URL) (bus.Unfurl, error) {
	data, ctype, err := r.get(ctx, "GET", raw, nil, map[string]string{"Accept": "text/html,application/xhtml+xml"})
	if err != nil {
		return bus.Unfurl{}, err
	}
	if ctype != "" && !strings.Contains(ctype, "html") {
		return bus.Unfurl{}, errNoPreview
	}
	pg := parsePage(data)
	u := bus.Unfurl{URL: raw, Kind: bus.UnfurlGeneric,
		Site:        pg.first("og:site_name", "twitter:site", "application-name"),
		Title:       pg.first("og:title", "twitter:title"),
		Description: pg.first("og:description", "twitter:description", "description"),
	}
	if u.Title == "" {
		u.Title = pg.title
	}
	if pg.oembed != "" && (u.Title == "" || u.Site == "") {
		if ref, err := p.Parse(pg.oembed); err == nil {
			var oe oembed
			if r.getJSON(ctx, "GET", ref.String(), nil, map[string]string{"Accept": "application/json"}, &oe) == nil {
				u.Title = cmp.Or(u.Title, oneLine(oe.Title))
				u.Site = cmp.Or(u.Site, oneLine(oe.ProviderName))
				u.Author = oneLine(oe.AuthorName)
			}
		}
	}
	if u.Title == "" && u.Description == "" {
		return bus.Unfurl{}, errNoPreview
	}
	u.Site = cmp.Or(u.Site, strings.TrimPrefix(p.Host, "www."))
	return u, nil
}
