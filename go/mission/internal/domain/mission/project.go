package mission

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Project struct {
	Name  string `json:"name"`
	Repo  string `json:"repo"`
	Label string `json:"label,omitempty"`
}

const projectNameMax = 40

var (
	projectNameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,39}$`)
	projectFacetRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

func (p Project) Validate() error {
	if !projectNameRE.MatchString(p.Name) || strings.HasSuffix(p.Name, " ") {
		return Problem("invalid_project", "a project name is 1–40 letters, digits, spaces, dots, dashes or underscores")
	}
	if !ValidSlug(p.Repo) {
		return Problem("invalid_project", "a project needs a registered repository slug")
	}
	if p.Label != "" {
		if _, _, ok := p.facet(); !ok {
			return Problem("invalid_project", "a project label is a mission facet such as project:missions")
		}
	}
	return nil
}

const LinearFacet = "linear"

func LinearLabel(projectID string) string { return LinearFacet + ":" + projectID }

func (p Project) FromLinear() bool { return strings.HasPrefix(p.Label, LinearFacet+":") }

func (r Record) Facets() Labels {
	if r.State.Ticket == nil || r.State.Ticket.Tracker != "linear" || r.State.Ticket.Project == "" {
		return r.Mission.Labels
	}
	out := Labels{}
	maps.Copy(out, r.Mission.Labels)
	out[LinearFacet] = r.State.Ticket.Project
	return out
}

type TrackerTicket struct {
	Repo     string    `json:"repo"`
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Text     string    `json:"text,omitempty"`
	URL      string    `json:"url"`
	State    string    `json:"state"`
	Kind     string    `json:"kind"`
	Priority string    `json:"priority,omitempty"`
	Assignee string    `json:"assignee,omitempty"`
	Parent   string    `json:"parent,omitempty"`
	Labels   []string  `json:"labels,omitempty"`
	Project  string    `json:"project,omitempty"`
	Mission  bool      `json:"mission,omitempty"`
	Updated  time.Time `json:"updated"`
}

type TrackerProject struct {
	Repo   string `json:"repo"`
	Team   string `json:"team"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Label  string `json:"label,omitempty"`
}

func (t TrackerProject) ImportedAs(ps []Project) (Project, bool) {
	i := slices.IndexFunc(ps, func(p Project) bool { return p.Repo == t.Repo && p.Label == t.Label })
	if i < 0 {
		return Project{}, false
	}
	return ps[i], true
}

var notInProjectNames = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func FreeProjectName(title string, taken []Project) string {
	base := strings.TrimLeft(notInProjectNames.ReplaceAllString(title, " "), " ._-")
	base = strings.TrimRight(base[:min(len(base), projectNameMax)], " ")
	base = cmp.Or(base, "Linear project")
	name := base
	for n := 2; slices.ContainsFunc(taken, func(p Project) bool { return strings.EqualFold(p.Name, name) }); n++ {
		tail := " " + strconv.Itoa(n)
		name = strings.TrimRight(base[:min(len(base), projectNameMax-len(tail))], " ") + tail
	}
	return name
}

func CheckNewProject(p Project, existing []Project) error {
	if err := p.Validate(); err != nil {
		return err
	}
	for _, e := range existing {
		if strings.EqualFold(e.Name, p.Name) {
			return Problem("exists", "a project named %s already exists", e.Name)
		}
		if e.Repo == p.Repo && e.Label == p.Label {
			return Problem("exists", "%s already takes those missions", e.Name)
		}
	}
	return nil
}

func (p Project) facet() (string, string, bool) {
	k, v, ok := strings.Cut(p.Label, ":")
	ok = ok && projectFacetRE.MatchString(k) && v != "" && !strings.ContainsAny(v, " \t\n")
	return k, v, ok
}

func (p Project) Matches(repo string, labels Labels) bool {
	if p.Repo != repo {
		return false
	}
	if p.Label == "" {
		return true
	}
	k, v, ok := p.facet()
	return ok && labels[k] == v
}

func ProjectName(ps []Project, repo string, labels Labels) string {
	if p, ok := ProjectFor(ps, repo, labels); ok {
		return p.Name
	}
	return repo
}

func ProjectFor(ps []Project, repo string, labels Labels) (Project, bool) {
	var hits []Project
	for _, p := range ps {
		if p.Matches(repo, labels) {
			hits = append(hits, p)
		}
	}
	if len(hits) == 0 {
		return Project{}, false
	}
	slices.SortFunc(hits, func(a, b Project) int {
		if (a.Label == "") != (b.Label == "") {
			if a.Label != "" {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return hits[0], true
}
