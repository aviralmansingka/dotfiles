package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/specmd"
)

const (
	missionLabel    = "mission"
	stepLabel       = "mission-step"
	checkpointLabel = "checkpoint"
	stateFacet      = "state"
)

type Specs struct {
	Repo, BaseURL, Owner string
	Token                func(context.Context) (string, error)
}

var _ missions.Specs = (*Specs)(nil)

type ghUser struct{ Login, Type string }

type ghIssue struct {
	ID          int64
	Number      int
	URL         string `json:"html_url"`
	Title, Body string
	State       string
	StateReason string `json:"state_reason"`
	Labels      []label
	Assignees   []ghUser
	UpdatedAt   time.Time       `json:"updated_at"`
	PullRequest json.RawMessage `json:"pull_request"`
}

type ghComment struct {
	ID        int64
	Body      string
	User      ghUser
	CreatedAt time.Time `json:"created_at"`
}

type meta struct {
	Handle     string `json:"handle"`
	ID         string `json:"id,omitempty"`
	Created    string `json:"created,omitempty"`
	Schema     int    `json:"schema,omitempty"`
	Step       string `json:"step,omitempty"`
	Checkpoint string `json:"checkpoint,omitempty"`
}

var metaRE = regexp.MustCompile(`\n*<!-- mission (\{[^\n]*?\}) -->\s*$`)

func withMeta(body string, m meta) string {
	b, _ := json.Marshal(m)
	return strings.TrimRight(body, "\n") + "\n\n<!-- mission " + string(b) + " -->\n"
}

func splitMeta(body string) (string, meta, bool) {
	var m meta
	loc := metaRE.FindStringSubmatchIndex(body)
	if loc == nil {
		return body, m, false
	}
	if json.Unmarshal([]byte(body[loc[2]:loc[3]]), &m) != nil || m.Handle == "" {
		return body, m, false
	}
	return body[:loc[0]] + "\n", m, true
}

func noteMarker(key string) string { return "<!-- mission:note " + key + " -->" }

func (g *Specs) api(ctx context.Context) (rest, error) {
	if !ValidRepo(g.Repo) {
		return rest{}, errors.New("github: expected owner/repo")
	}
	tok := g.Token
	if tok == nil {
		tok = token
	}
	key, err := tok(ctx)
	if err != nil {
		return rest{}, err
	}
	return rest{ctx: ctx, base: cmp.Or(g.BaseURL, "https://api.github.com") + "/repos/" + g.Repo, key: key}, nil
}

func facets(labels []label) mission.Labels {
	out := mission.Labels{}
	for _, l := range labels {
		k, v, ok := strings.Cut(l.Name, ":")
		if ok && k != stateFacet && k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func labelNames(role string, facetLabels mission.Labels, previous []label) []string {
	names := []string{role}
	for k, v := range facetLabels {
		names = append(names, k+":"+v)
	}
	for _, l := range previous {
		k, _, facet := strings.Cut(l.Name, ":")
		keep := facet && k == stateFacet || !facet && l.Name != missionLabel && l.Name != stepLabel && l.Name != checkpointLabel
		if keep {
			names = append(names, l.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func sameLabels(a []label, b []string) bool {
	var names []string
	for _, l := range a {
		names = append(names, l.Name)
	}
	slices.Sort(names)
	return slices.Equal(names, b)
}

func (api rest) issue(n string) (ghIssue, error) {
	var it ghIssue
	err := api.request("GET", "/issues/"+n, nil, &it)
	return it, err
}

func (api rest) parent(t mission.Ticket, handle string) (ghIssue, error) {
	if t.Tracker != "github" {
		return ghIssue{}, fmt.Errorf("github: ticket belongs to %s", t.Tracker)
	}
	n, err := strconv.Atoi(t.ID)
	if err != nil || n < 1 {
		return ghIssue{}, errors.New("github: invalid ticket")
	}
	it, err := api.issue(t.ID)
	if err != nil {
		return it, err
	}
	_, m, ok := splitMeta(it.Body)
	if it.Number != n || it.PullRequest != nil || !strings.EqualFold(it.URL, t.URL) || !ok || handle != "" && m.Handle != handle {
		return it, fmt.Errorf("github: #%d is not the mission issue for %s", n, cmp.Or(handle, "this ticket"))
	}
	return it, nil
}

func (api rest) adopt(handle string) (ghIssue, error) {
	all, err := list[ghIssue](api, "/issues?labels="+missionLabel+"&state=all&")
	if err != nil {
		return ghIssue{}, err
	}
	for _, it := range all {
		if _, m, ok := splitMeta(it.Body); ok && it.PullRequest == nil && m.Handle == handle && m.Step == "" && m.Checkpoint == "" {
			return it, nil
		}
	}
	return ghIssue{}, nil
}

type wanted struct {
	key   string
	role  string
	page  specmd.Page
	meta  meta
	found ghIssue
	ok    bool
}

func desired(s missions.Spec) []wanted {
	var out []wanted
	placed := map[string]bool{}
	for _, st := range s.Mission.Steps {
		out = append(out, wanted{key: st.ID, role: stepLabel, page: specmd.StepPage(st), meta: meta{Handle: s.Handle, Step: st.ID}})
		for _, cp := range s.Mission.Checkpoints {
			if cp.After == st.ID {
				out = append(out, wanted{key: cp.ID, role: checkpointLabel, page: specmd.CheckpointPage(cp), meta: meta{Handle: s.Handle, Checkpoint: cp.ID}})
				placed[cp.ID] = true
			}
		}
	}
	for _, cp := range s.Mission.Checkpoints {
		if !placed[cp.ID] {
			out = append(out, wanted{key: cp.ID, role: checkpointLabel, page: specmd.CheckpointPage(cp), meta: meta{Handle: s.Handle, Checkpoint: cp.ID}})
		}
	}
	return out
}

func (g *Specs) Publish(ctx context.Context, s missions.Spec, t *mission.Ticket) (mission.Ticket, error) {
	api, err := g.api(ctx)
	if err != nil {
		return mission.Ticket{}, err
	}
	var parent ghIssue
	if t != nil {
		parent, err = api.parent(*t, s.Handle)
	} else {
		parent, err = api.adopt(s.Handle)
	}
	if err != nil {
		return mission.Ticket{}, err
	}
	m := s.Mission
	page := specmd.MissionPage(m)
	body := withMeta(page.Body, meta{Handle: s.Handle, ID: m.ID, Created: m.Created, Schema: m.Schema})
	fields := map[string]any{"title": page.Title, "body": body, "labels": labelNames(missionLabel, page.Labels, parent.Labels)}
	if parent.Number == 0 {
		if err := api.request("POST", "/issues", fields, &parent); err != nil {
			return mission.Ticket{}, err
		}
		if parent.Number < 1 || parent.URL == "" || parent.ID == 0 {
			return mission.Ticket{}, errors.New("github: incomplete issue response")
		}
	} else if err := api.patch(parent, fields); err != nil {
		return mission.Ticket{}, err
	}
	pn := strconv.Itoa(parent.Number)
	subs, err := list[ghIssue](api, "/issues/"+pn+"/sub_issues?")
	if err != nil {
		return mission.Ticket{}, err
	}
	want := desired(s)
	keep := map[int]bool{}
	for i := range want {
		w := &want[i]
		_, title := specmd.Key(w.page.Title)
		for _, pass := range []func(ghIssue) bool{
			func(sub ghIssue) bool { k, _ := specmd.Key(sub.Title); return k == w.key },
			func(sub ghIssue) bool {
				k, rest := specmd.Key(sub.Title)
				return k == "" && strings.EqualFold(rest, title)
			},
		} {
			if j := slices.IndexFunc(subs, func(sub ghIssue) bool { return !keep[sub.Number] && pass(sub) }); j >= 0 && !w.ok {
				w.found, w.ok = subs[j], true
				keep[subs[j].Number] = true
			}
		}
		fields := map[string]any{"title": w.page.Title, "body": withMeta(w.page.Body, w.meta), "labels": labelNames(w.role, w.page.Labels, w.found.Labels)}
		if !w.ok {
			var created ghIssue
			if err := api.request("POST", "/issues", fields, &created); err != nil {
				return mission.Ticket{}, err
			}
			if err := api.request("POST", "/issues/"+pn+"/sub_issues", map[string]any{"sub_issue_id": created.ID}, nil); err != nil {
				return mission.Ticket{}, err
			}
			subs = append(subs, created)
			w.found, w.ok = created, true
			keep[created.Number] = true
			continue
		}
		if w.found.State == "closed" && w.found.StateReason == missions.NotPlanned {
			fields["state"] = "open"
		}
		if err := api.patch(w.found, fields); err != nil {
			return mission.Ticket{}, err
		}
	}
	for _, sub := range subs {
		if k, _ := specmd.Key(sub.Title); k != "" && !keep[sub.Number] && !(sub.State == "closed" && sub.StateReason == missions.NotPlanned) {
			if err := api.request("PATCH", "/issues/"+strconv.Itoa(sub.Number), map[string]any{"state": "closed", "state_reason": missions.NotPlanned}, nil); err != nil {
				return mission.Ticket{}, err
			}
		}
	}
	if err := api.order(pn, subs, want); err != nil {
		return mission.Ticket{}, err
	}
	return mission.Ticket{Tracker: "github", ID: pn, URL: parent.URL, BlockHash: specmd.Hash(m)}, nil
}

func (api rest) patch(it ghIssue, fields map[string]any) error {
	changed := false
	for k, v := range fields {
		switch k {
		case "title":
			changed = changed || it.Title != v
		case "body":
			changed = changed || it.Body != v
		case "labels":
			changed = changed || !sameLabels(it.Labels, v.([]string))
		default:
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return api.request("PATCH", "/issues/"+strconv.Itoa(it.Number), fields, nil)
}

func (api rest) order(parent string, subs []ghIssue, want []wanted) error {
	current := make([]int64, 0, len(subs))
	for _, s := range subs {
		current = append(current, s.ID)
	}
	for i, w := range want {
		id := w.found.ID
		at := slices.Index(current, id)
		var anchor map[string]any
		switch {
		case i == 0 && at != 0:
			anchor = map[string]any{"sub_issue_id": id, "before_id": current[0]}
		case i > 0:
			prev := slices.Index(current, want[i-1].found.ID)
			if at == prev+1 {
				continue
			}
			anchor = map[string]any{"sub_issue_id": id, "after_id": want[i-1].found.ID}
		default:
			continue
		}
		if err := api.request("PATCH", "/issues/"+parent+"/sub_issues/priority", anchor, nil); err != nil {
			return err
		}
		current = slices.DeleteFunc(current, func(x int64) bool { return x == id })
		if i == 0 {
			current = slices.Insert(current, 0, id)
		} else {
			current = slices.Insert(current, slices.Index(current, want[i-1].found.ID)+1, id)
		}
	}
	return nil
}

func item(key string, it ghIssue, owner string) missions.Item {
	state := ""
	for _, l := range it.Labels {
		if v, ok := strings.CutPrefix(l.Name, stateFacet+":"); ok {
			state = v
		}
	}
	reason := ""
	if it.State == "closed" {
		reason = cmp.Or(it.StateReason, missions.Completed)
	}
	assigned := owner != "" && slices.ContainsFunc(it.Assignees, func(u ghUser) bool { return strings.EqualFold(u.Login, owner) })
	return missions.Item{Key: key, Ref: strconv.Itoa(it.Number), URL: it.URL, State: state, Closed: it.State == "closed", Reason: reason, Assigned: assigned, UpdatedAt: it.UpdatedAt}
}

func (g *Specs) Fetch(ctx context.Context, t mission.Ticket, since time.Time) (missions.Snapshot, error) {
	var snap missions.Snapshot
	api, err := g.api(ctx)
	if err != nil {
		return snap, err
	}
	parent, err := api.parent(t, "")
	if err != nil {
		return snap, err
	}
	body, m, _ := splitMeta(parent.Body)
	repo, slug, err := mission.SplitHandle(m.Handle)
	if err != nil {
		return snap, fmt.Errorf("github: #%d: %w", parent.Number, err)
	}
	spec := mission.Mission{ID: m.ID, Created: m.Created, Schema: m.Schema, Repo: repo, Slug: slug}
	specmd.ParseMission(specmd.Page{Title: parent.Title, Body: body, Labels: facets(parent.Labels)}, &spec)
	snap.Items = append(snap.Items, item("", parent, g.Owner))
	subs, err := list[ghIssue](api, "/issues/"+t.ID+"/sub_issues?")
	if err != nil {
		return snap, err
	}
	for _, sub := range subs {
		body, _, _ := splitMeta(sub.Body)
		p := specmd.Page{Title: sub.Title, Body: body, Labels: facets(sub.Labels)}
		key, _ := specmd.Key(sub.Title)
		checkpoint := strings.HasPrefix(key, "C") || key == "" && slices.ContainsFunc(sub.Labels, func(l label) bool { return l.Name == checkpointLabel })
		removed := sub.State == "closed" && sub.StateReason == missions.NotPlanned
		if key == "" {
			key = "#" + strconv.Itoa(sub.Number)
		}
		snap.Items = append(snap.Items, item(key, sub, g.Owner))
		if removed {
			continue
		}
		if checkpoint {
			cp := specmd.ParseCheckpoint(p)
			spec.Checkpoints = append(spec.Checkpoints, cp)
		} else {
			spec.Steps = append(spec.Steps, specmd.ParseStep(p))
		}
	}
	snap.Spec = missions.Spec{Handle: m.Handle, Mission: spec}
	if since.IsZero() {
		return snap, nil
	}
	for _, it := range snap.Items {
		cs, err := list[ghComment](api, "/issues/"+it.Ref+"/comments?since="+url.QueryEscape(since.UTC().Format(time.RFC3339))+"&")
		if err != nil {
			return snap, err
		}
		for _, c := range cs {
			if c.CreatedAt.Before(since) || strings.Contains(c.Body, "<!-- mission:note ") {
				continue
			}
			snap.Comments = append(snap.Comments, missions.Comment{Item: it.Key, ID: strconv.FormatInt(c.ID, 10), Author: c.User.Login, Body: c.Body, At: c.CreatedAt})
		}
	}
	return snap, nil
}

func (g *Specs) Project(ctx context.Context, t mission.Ticket, v missions.View) error {
	api, err := g.api(ctx)
	if err != nil {
		return err
	}
	parent, err := api.parent(t, "")
	if err != nil {
		return err
	}
	issues := map[string]ghIssue{"": parent}
	subs, err := list[ghIssue](api, "/issues/"+t.ID+"/sub_issues?")
	if err != nil {
		return err
	}
	for _, sub := range subs {
		if k, _ := specmd.Key(sub.Title); k != "" {
			issues[k] = sub
		}
	}
	for _, view := range v.Items {
		it, ok := issues[view.Key]
		if !ok {
			return fmt.Errorf("github: %s has no issue for %s", t.URL, view.Key)
		}
		fields := map[string]any{}
		var names []string
		for _, l := range it.Labels {
			if !strings.HasPrefix(l.Name, stateFacet+":") {
				names = append(names, l.Name)
			}
		}
		if view.State != "" {
			names = append(names, stateFacet+":"+view.State)
		}
		slices.Sort(names)
		if !sameLabels(it.Labels, names) {
			fields["labels"] = names
		}
		reason := cmp.Or(view.Reason, missions.Completed)
		switch {
		case view.Closed && (it.State != "closed" || it.StateReason != reason):
			fields["state"], fields["state_reason"] = "closed", reason
		case !view.Closed && it.State == "closed":
			fields["state"] = "open"
		}
		if view.Assign && g.Owner != "" && !slices.ContainsFunc(it.Assignees, func(u ghUser) bool { return strings.EqualFold(u.Login, g.Owner) }) {
			var logins []string
			for _, u := range it.Assignees {
				logins = append(logins, u.Login)
			}
			fields["assignees"] = append(logins, g.Owner)
		}
		if len(fields) == 0 {
			continue
		}
		if err := api.request("PATCH", "/issues/"+strconv.Itoa(it.Number), fields, nil); err != nil {
			return err
		}
	}
	comments := map[string][]ghComment{}
	for _, n := range v.Notes {
		it, ok := issues[n.Item]
		if !ok {
			return fmt.Errorf("github: %s has no issue for %s", t.URL, n.Item)
		}
		path := "/issues/" + strconv.Itoa(it.Number) + "/comments"
		if _, ok := comments[n.Item]; !ok {
			cs, err := list[ghComment](api, path+"?")
			if err != nil {
				return err
			}
			comments[n.Item] = cs
		}
		marker := noteMarker(n.Key)
		text := strings.TrimRight(n.Body, "\n") + "\n\n" + marker
		i := slices.IndexFunc(comments[n.Item], func(c ghComment) bool { return strings.Contains(c.Body, marker) })
		switch {
		case i < 0:
			var created ghComment
			if err := api.request("POST", path, map[string]string{"body": text}, &created); err != nil {
				return err
			}
			comments[n.Item] = append(comments[n.Item], created)
		case comments[n.Item][i].Body != text:
			if err := api.request("PATCH", "/issues/comments/"+strconv.FormatInt(comments[n.Item][i].ID, 10), map[string]string{"body": text}, nil); err != nil {
				return err
			}
			comments[n.Item][i].Body = text
		}
	}
	return nil
}

func (g *Specs) Changed(ctx context.Context, since time.Time) ([]string, error) {
	api, err := g.api(ctx)
	if err != nil {
		return nil, err
	}
	all, err := list[ghIssue](api, "/issues?state=all&sort=updated&direction=asc&since="+url.QueryEscape(since.UTC().Format(time.RFC3339))+"&")
	if err != nil {
		return nil, err
	}
	var handles []string
	for _, it := range all {
		if it.PullRequest != nil || !slices.ContainsFunc(it.Labels, func(l label) bool {
			return l.Name == missionLabel || l.Name == stepLabel || l.Name == checkpointLabel
		}) {
			continue
		}
		if _, m, ok := splitMeta(it.Body); ok && !slices.Contains(handles, m.Handle) {
			handles = append(handles, m.Handle)
		}
	}
	return handles, nil
}
