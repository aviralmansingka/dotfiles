package holotable

import (
	"sort"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

// channelsSection is the fold key of the "Channels" section, which holds
// every channel that is not a mission channel. No channel path starts with
// #, so it never collides with a repo section's key.
const channelsSection = "#channels"

type section struct {
	Key      string
	Name     string
	Project  bool
	Channels []sectionChannel
}

type sectionChannel struct {
	Path     string
	Name     string
	Unread   int64
	Private  bool
	Archived *time.Time
	Status   string
}

func (ch sectionChannel) completed() bool {
	return ch.Archived == nil && mission.MissionStatus(ch.Status).Completed()
}

// missionParts splits a mission channel path m/<repo>/<rest> into the repo
// and the name shown under the repo's section. m/<repo>/<slug>/x shows as
// <slug>/x, and the channel m/<repo> itself shows as <repo>.
func missionParts(path string) (repo, name string, ok bool) {
	segs := strings.SplitN(path, "/", 3)
	if len(segs) < 2 || segs[0] != "m" || segs[1] == "" {
		return "", "", false
	}
	if len(segs) == 2 || segs[2] == "" {
		return segs[1], segs[1], true
	}
	return segs[1], segs[2], true
}

// channelName is the name a channel shows after #: the part under its repo
// for a mission channel, else the whole path.
func channelName(path string) string {
	if _, name, ok := missionParts(path); ok {
		return name
	}
	return path
}

func projectKey(name string) string { return "p/" + name }

func buildSections(channels []bus.Channel, book ProjectBook) []section {
	general := section{Key: channelsSection, Name: "Channels"}
	projects := map[string]*section{}
	repos := map[string]*section{}
	for _, ch := range channels {
		row := sectionChannel{Path: ch.Path, Name: ch.Path, Unread: ch.Unread, Private: ch.Private, Archived: ch.ArchivedAt, Status: book.Status[ch.Path]}
		repo, name, ok := missionParts(ch.Path)
		if isComms(view{entryChannel, ch.Path}) {
			continue
		}
		if !ok {
			general.Channels = append(general.Channels, row)
			continue
		}
		row.Name = name
		if p, ok := mission.ProjectFor(book.Projects, repo, book.Labels[ch.Path]); ok {
			sec := projects[p.Name]
			if sec == nil {
				sec = &section{Key: projectKey(p.Name), Name: p.Name, Project: true}
				projects[p.Name] = sec
			}
			sec.Channels = append(sec.Channels, row)
			continue
		}
		sec := repos[repo]
		if sec == nil {
			sec = &section{Key: "m/" + repo, Name: repo}
			repos[repo] = sec
		}
		sec.Channels = append(sec.Channels, row)
	}
	var out []section
	if len(general.Channels) > 0 {
		out = append(out, general)
	}
	for _, p := range book.Projects {
		if sec := projects[p.Name]; sec != nil {
			out = append(out, *sec)
		}
	}
	names := make([]string, 0, len(repos))
	for name := range repos {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, *repos[name])
	}
	for i := range out {
		chs := out[i].Channels
		sort.SliceStable(chs, func(a, b int) bool {
			if chs[a].Name != chs[b].Name {
				return chs[a].Name < chs[b].Name
			}
			return chs[a].Path < chs[b].Path
		})
	}
	return out
}

func visibleSections(secs []section, showArchived bool) []section {
	var out []section
	for _, sec := range secs {
		var chs []sectionChannel
		for _, ch := range sec.Channels {
			if ch.Archived == nil || showArchived {
				chs = append(chs, ch)
			}
		}
		if len(chs) > 0 {
			sec.Channels = chs
			out = append(out, sec)
		}
	}
	return out
}

func (m *Model) sections() []section {
	return visibleSections(buildSections(m.channels, m.book), m.showArchived)
}

// channelOrder lists every channel in sidebar order, folded sections included.
func channelOrder(secs []section) []sectionChannel {
	var out []sectionChannel
	for _, s := range secs {
		out = append(out, s.Channels...)
	}
	return out
}

func (m *Model) sectionOf(path string) string {
	for _, sec := range buildSections(m.channels, m.book) {
		for _, ch := range sec.Channels {
			if ch.Path == path {
				return sec.Key
			}
		}
	}
	return channelsSection
}
