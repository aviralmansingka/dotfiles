package holotable

import (
	"image/color"
	"strconv"
	"strings"
	"unicode"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Role is a mission actor's role, read from its profile name.
type Role int

const (
	RoleUnknown   Role = iota // a profile that names no known role
	RoleHuman                 // a bare user, such as aviral
	RoleCommander             // commander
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

// RoleBadge reads an actor id, user or user/profile, as a role badge. The
// profile is <role>-<mission>[-<n>]: the first segment is the role, a last
// segment of digits is n, and the segments between are the mission, so the
// parse never depends on the mission's name.
//
//	aviral                       AV   human (the user's first two letters)
//	aviral/commander             CO   commander
//	aviral/captain-bus-store     C    captain, one per mission, never numbered
//	aviral/trooper-bus-store-12  T12  trooper
//	aviral/judge-bus-store-1     J1   judge
//	aviral/scout-bus-store-1     R1   scout
//	aviral/trooper-bus-store     T    trooper without a number
//	aviral/pi-editor             PE   unknown: the profile's initials
//
// n is 0 when the profile has no number. The role is matched without regard
// to case; the badge is upper case. An empty profile (aviral/) reads as the
// bare user.
func RoleBadge(actorID string) (badge string, role Role, mission string, n int) {
	user, profile, _ := strings.Cut(actorID, "/")
	if profile == "" {
		if user == "" {
			return "?", RoleUnknown, "", 0
		}
		return upperPrefix(user, 2), RoleHuman, "", 0
	}
	segs := strings.Split(profile, "-")
	num := ""
	if len(segs) >= 2 && allDigits(segs[len(segs)-1]) {
		num = segs[len(segs)-1]
		segs = segs[:len(segs)-1]
		n, _ = strconv.Atoi(num)
		num = strconv.Itoa(n) // 007 is 7
	}
	mission = strings.Join(segs[1:], "-")
	switch strings.ToLower(segs[0]) {
	case "commander":
		return "CO", RoleCommander, mission, n
	case "captain":
		return "C", RoleCaptain, mission, n
	case "trooper":
		role = RoleTrooper
	case "judge":
		role = RoleJudge
	case "scout":
		role = RoleScout
	default:
		return initials(actorID, 2), RoleUnknown, "", 0
	}
	if num == "" {
		return roleLetters[role], role, mission, 0
	}
	return roleLetters[role] + num, role, mission, n
}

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

// upperPrefix is the first n letters or digits of s, upper case.
func upperPrefix(s string, n int) string {
	var rs []rune
	for _, r := range s {
		if len(rs) == n {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			rs = append(rs, unicode.ToUpper(r))
		}
	}
	if len(rs) == 0 {
		return "?"
	}
	return string(rs)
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

// badge is an actor's role badge as a coloured block at its own width, at
// most badgeW cells; a longer one (T1234) is cut with ….
func (m *Model) badge(actor string) string {
	b, role, _, _ := RoleBadge(actor)
	if lg.Width(b) > badgeW {
		b = ansi.Truncate(b, badgeW, "…")
	}
	return lg.NewStyle().Background(m.roleColor(actor, role)).Foreground(m.pal.pillText).Bold(true).Render(b)
}

// avatar is the badge padded to badgeW cells, left-aligned, the padding in
// the badge's colour: the avatar column of messages.
func (m *Model) avatar(actor string) string {
	b, role, _, _ := RoleBadge(actor)
	b = ansi.Truncate(b, badgeW, "…")
	b += strings.Repeat(" ", max(0, badgeW-lg.Width(b)))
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
// from two missions would collide; empty otherwise.
func missionSuffix(actor, channel string) string {
	if strings.HasPrefix(channel, "m/") {
		return ""
	}
	_, role, mission, _ := RoleBadge(actor)
	if mission == "" || (role != RoleCaptain && role != RoleTrooper && role != RoleJudge && role != RoleScout) {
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
