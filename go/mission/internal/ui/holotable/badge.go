package holotable

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"unicode"

	lg "charm.land/lipgloss/v2"
)

// Role is a mission actor's role, read from its profile name.
type Role int

const (
	RoleUnknown   Role = iota // a profile that names no known role
	RoleHuman                 // a bare user, such as aviral: a general
	RoleCommander             // commander[-<repo>]
	RoleCaptain               // captain-<mission>
	RoleTrooper               // trooper-<mission>[-<n>]
	RoleJudge                 // judge-<mission>[-<n>]
	RoleScout                 // scout-<mission>[-<n>]
)

func (r Role) String() string {
	return [...]string{"unknown", "human", "commander", "captain", "trooper", "judge", "scout"}[r]
}

// badgeW is the avatar column's width: every badge is padded to it.
const badgeW = 3

// roleLetters are the badge letters of the numbered roles. A scout is R, for
// recon, so its badge never reads as a step id such as S01.
var roleLetters = map[Role]string{RoleTrooper: "T", RoleJudge: "J", RoleScout: "R"}

// RoleBadge reads an actor id, user or user/profile, as a role badge of
// exactly badgeW cells. The profile is <role>-<mission>[-<n>]: the
// first segment is the role, a last segment of digits is n, and the
// segments between are the mission, so the parse never depends on the
// mission's name.
//
//	aviral                       AVI  human, a general: the user's first
//	                                  three letters
//	bo                           BO   a shorter name is padded with spaces
//	aviral/commander-dotfiles    COM  commander of the dotfiles repo
//	aviral/commander             COM  a commander with no repo
//	aviral/captain-bus-store     CAP  captain, one per mission, never numbered
//	aviral/trooper-bus-store-12  T12  trooper: n zero-padded to two digits
//	aviral/judge-bus-store-1     J01  judge
//	aviral/scout-bus-store-1     R01  scout
//	aviral/trooper-bus-store     T01  no number reads as 1
//	aviral/judge-bus-store-100   J++  100 and over: the full name beside it
//	                                  tells them apart
//	aviral/pi-editor             PIE  unknown: the profile's first three
//	                                  letters or digits
//
// mission is the captain's, trooper's, judge's or scout's mission, and the
// commander's repo. n is the profile's number, 0 when it has none; for a trooper, judge or
// scout it is the number the badge shows, 1 when the profile has none. The role is
// matched without regard to case; the badge is upper case. An empty profile
// (aviral/) reads as the bare user.
func RoleBadge(actorID string) (badge string, role Role, mission string, n int) {
	user, profile, _ := strings.Cut(actorID, "/")
	if profile == "" {
		if user == "" {
			return padBadge("?"), RoleUnknown, "", 0
		}
		return padBadge(upperPrefix(user, badgeW)), RoleHuman, "", 0
	}
	segs := strings.Split(profile, "-")
	numbered := false
	if len(segs) >= 2 && allDigits(segs[len(segs)-1]) {
		n, _ = strconv.Atoi(segs[len(segs)-1]) // 007 is 7
		segs, numbered = segs[:len(segs)-1], true
	}
	mission = strings.Join(segs[1:], "-")
	switch strings.ToLower(segs[0]) {
	case "commander":
		return "COM", RoleCommander, mission, n
	case "captain":
		return "CAP", RoleCaptain, mission, n
	case "trooper":
		role = RoleTrooper
	case "judge":
		role = RoleJudge
	case "scout":
		role = RoleScout
	default:
		return padBadge(upperPrefix(profile, badgeW)), RoleUnknown, "", 0
	}
	if !numbered {
		n = 1
	}
	if n >= 100 {
		return roleLetters[role] + "++", role, mission, n
	}
	return fmt.Sprintf("%s%02d", roleLetters[role], n), role, mission, n
}

// padBadge pads a badge with spaces to badgeW cells.
func padBadge(b string) string { return b + strings.Repeat(" ", max(0, badgeW-lg.Width(b))) }

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// upperPrefix is the leading letters or digits of s, upper case, that fit
// in n cells: a wide character takes two.
func upperPrefix(s string, n int) string {
	out := ""
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			continue
		}
		next := out + string(unicode.ToUpper(r))
		if lg.Width(next) > n {
			break
		}
		out = next
	}
	if out == "" {
		return "?"
	}
	return out
}

// roleColor is the badge colour: by role, not by person; an unknown role
// keeps the actor's stable hash colour.
func (m *Model) roleColor(actor string, role Role) color.Color {
	switch role {
	case RoleHuman:
		return m.pal.roleHuman
	case RoleCommander:
		return m.pal.roleCommander
	case RoleCaptain:
		return m.pal.roleCaptain
	case RoleTrooper:
		return m.pal.roleTrooper
	case RoleJudge:
		return m.pal.roleJudge
	case RoleScout:
		return m.pal.roleScout
	}
	return m.pal.author(actor)
}

// badge is an actor's role badge as a coloured block, badgeW cells wide.
func (m *Model) badge(actor string) string {
	b, role, _, _ := RoleBadge(actor)
	return lg.NewStyle().Background(m.roleColor(actor, role)).Foreground(m.pal.pillText).Bold(true).Render(b)
}

// avatar is the badge in the avatar column of messages: every badge is
// badgeW cells, so it fills the column exactly.
func (m *Model) avatar(actor string) string {
	b, role, _, _ := RoleBadge(actor)
	return lg.NewStyle().Background(m.roleColor(actor, role)).Foreground(m.pal.pillText).Bold(true).Render(b)
}

// actingUser is the user part of the acting actor.
func (m *Model) actingUser() string {
	user, _, _ := strings.Cut(m.actor, "/")
	return user
}

// via is " via <user>" for an actor of another user, and empty for one of
// the acting user, whose name needs no owner.
func (m *Model) via(actor string) string {
	if user, _, ok := strings.Cut(actor, "/"); ok && user != m.actingUser() {
		return " via " + user
	}
	return ""
}

// who is an actor's long name: the full profile, then " via <user>" only for
// another user's actor.
func (m *Model) who(actor string) string { return shortName(actor) + m.via(actor) }

// missionSuffix is " · <mission>" for a mission role (captain, trooper,
// judge, scout) in a cross-mission channel, one outside m/, where badges
// from two missions would collide; and " · <repo>" for a repo's commander
// outside that repo's channels, m/<repo> and under it. Empty otherwise: a
// bare commander has no repo to name.
func missionSuffix(actor, channel string) string {
	_, role, mission, _ := RoleBadge(actor)
	if mission == "" {
		return ""
	}
	switch role {
	case RoleCommander:
		if channel == "m/"+mission || strings.HasPrefix(channel, "m/"+mission+"/") {
			return ""
		}
	case RoleCaptain, RoleTrooper, RoleJudge, RoleScout:
		if strings.HasPrefix(channel, "m/") {
			return ""
		}
	default:
		return ""
	}
	return " · " + mission
}

// stackMost is how many participant badges a thread summary shows.
const stackMost = 4

// badgeStack is a thread's participants as badges separated by spaces, at
// most most of them, then +N for the rest.
func (m *Model) badgeStack(actors []string, most int) string {
	var parts []string
	for i, a := range actors {
		if i == most && most > 0 {
			parts = append(parts, m.pal.fg(m.pal.muted).Render("+"+strconv.Itoa(len(actors)-most)))
			break
		}
		parts = append(parts, m.badge(a))
	}
	return strings.Join(parts, " ")
}
