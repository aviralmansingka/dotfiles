package mission

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

type Project struct {
	Name  string `json:"name"`
	Repo  string `json:"repo"`
	Label string `json:"label,omitempty"`
}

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
