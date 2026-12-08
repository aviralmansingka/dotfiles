package holotable

import (
	"sort"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

// channelsSection is the fold key of the "Channels" section, which holds
// every channel that is not a mission channel. No channel path starts with
// #, so it never collides with a repo section's key.
const channelsSection = "#channels"

// section is one Slack-style sidebar section. "Channels" holds the ordinary
// channels; each repo gets a section of its own, named after the repo, that
// holds its mission channels. Key is the fold key saved in holotable.json:
// "#channels", or "m/<repo>" for a repo section.
type section struct {
	Key      string
	Name     string
	Channels []sectionChannel
}

// sectionChannel is one channel row: its path and the name shown after #.
type sectionChannel struct {
	Path   string
	Name   string
	Unread int64
	// Private channels are listed for the actor who made one or posted in
	// it, marked "private".
	Private bool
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

// buildSections groups channels into the Channels section, first, and one
// section per repo, in repo order. Channels sort by name inside a section.
// An empty Channels section is left out.
func buildSections(channels []bus.Channel) []section {
	general := section{Key: channelsSection, Name: "Channels"}
	repos := map[string]*section{}
	for _, ch := range channels {
		repo, name, ok := missionParts(ch.Path)
		if !ok {
			general.Channels = append(general.Channels, sectionChannel{Path: ch.Path, Name: ch.Path, Unread: ch.Unread, Private: ch.Private})
			continue
		}
		sec := repos[repo]
		if sec == nil {
			sec = &section{Key: "m/" + repo, Name: repo}
			repos[repo] = sec
		}
		sec.Channels = append(sec.Channels, sectionChannel{Path: ch.Path, Name: name, Unread: ch.Unread, Private: ch.Private})
	}
	var out []section
	if len(general.Channels) > 0 {
		out = append(out, general)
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

// sectionOf is the fold key of the section a channel sits in.
func sectionOf(path string) string {
	if repo, _, ok := missionParts(path); ok {
		return "m/" + repo
	}
	return channelsSection
}

// channelOrder lists every channel in sidebar order, folded sections included.
func channelOrder(secs []section) []sectionChannel {
	var out []sectionChannel
	for _, s := range secs {
		out = append(out, s.Channels...)
	}
	return out
}
