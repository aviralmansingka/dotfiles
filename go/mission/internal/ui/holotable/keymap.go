package holotable

import (
	"slices"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

type action int

const (
	actNone action = iota
	actQuit
	actDown
	actUp
	actTop
	actBottom
	actHalfDown
	actHalfUp
	actLeft
	actRight
	actOpen
	actEscape
	actFocusNext
	actFocusPrev
	actFind
	actMenu
	actGo
	actHelp
	actNextUnread
	actInsert
	actReply
	actAnswer
	actMaximize
	actDone
	actSnooze
	actAdvance
	actNew
	actToggleDone
	actModel
	actSpecEdits
	actWindow
	actZoomIn
	actZoomOut
	actOpenAgent
	actOpenChat
	actMark
	actOpenFile
	actYankFile
	actViewFile
	actMarkRead
	actMarkUnread
	actMarkThrough
	actRun
)

type screenID int

const (
	screenSidebar screenID = iota
	screenDrawer
	screenChannel
	screenThread
	screenInbox
	screenTags
	screenScheduled
	screenTasks
	screenTaskCard
	screenBoard
	screenMission
	screenEdits
	screenClones
	screenClonesDay
	screenTickets
	screenTicket
	screenProjects
	screenComms
	screenCommsMission
	screenNotes
)

var screenNames = map[screenID]string{
	screenSidebar:      "Channel list",
	screenDrawer:       "Channel list",
	screenChannel:      "Channel",
	screenThread:       "Thread",
	screenInbox:        "Inbox",
	screenTags:         "Tags",
	screenScheduled:    "Scheduled",
	screenTasks:        "Tasks",
	screenTaskCard:     "Task",
	screenBoard:        "Missions",
	screenMission:      "Mission",
	screenEdits:        "Spec edits",
	screenClones:       "Clones",
	screenClonesDay:    "Clones, one day",
	screenTickets:      "Tickets",
	screenTicket:       "Ticket",
	screenProjects:     "Projects",
	screenComms:        "Comms",
	screenCommsMission: "Mission in Comms",
	screenNotes:        "Notes in Comms",
}

type Binding struct {
	key.Binding
	action action
}

func bind(act action, label, desc string, keys ...string) Binding {
	return Binding{Binding: key.NewBinding(key.WithKeys(keys...), key.WithHelp(label, desc)), action: act}
}

func unlisted(act action, keys ...string) Binding { return bind(act, "", "", keys...) }

func (b Binding) listed() bool { return b.Help().Key != "" }

var sharedKeys = []Binding{
	bind(actDown, "j k", "move", "j", "down"),
	unlisted(actUp, "k", "up"),
	bind(actOpen, "enter", "open", "enter"),
	bind(actEscape, "esc", "back one level", "esc"),
	bind(actFocusNext, "tab", "next pane; shift+tab goes back", "tab", "ctrl+l"),
	unlisted(actFocusPrev, "shift+tab", "ctrl+h"),
	bind(actFind, "/", "find a message, channel, thread or person", "/"),
	bind(actMenu, "space", "everything you can do here", "space"),
	bind(actGo, "g", "go to a place, such as gm; gg is the top", "g"),
	bind(actHelp, "?", "this screen's keys", "?"),
	bind(actBottom, "G", "bottom", "G"),
	bind(actHalfDown, "ctrl+d ctrl+u", "half a page down or up", "ctrl+d"),
	unlisted(actHalfUp, "ctrl+u"),
	bind(actQuit, "ctrl+c", "quit", "ctrl+c"),
}

const findOrFilter = "find; by: label: text: filter this list"

var screenKeys = map[screenID][]Binding{
	screenSidebar: {
		bind(actNextUnread, "]", "next channel with unread", "]"),
		bind(actOpen, "enter", "open; on a section, fold it", "enter"),
		bind(actMenu, "space", "watch, archive, new channel", "space"),
	},
	screenDrawer: {
		bind(actLeft, "h l", "Channels, Inbox, Threads, Tasks", "h", "left"),
		unlisted(actRight, "l", "right"),
		bind(actNextUnread, "]", "next channel with unread", "]"),
		bind(actOpen, "enter", "open; on a section, fold it", "enter"),
		bind(actMenu, "space", "watch, archive, new channel", "space"),
	},
	screenChannel: {
		bind(actInsert, "i", "write", "i"),
		bind(actReply, "r", "reply to the message", "r"),
		bind(actRun, "e", "run the message's commands", "e"),
		bind(actOpenAgent, "o", "open the agent", "o"),
		bind(actNextUnread, "]", "next channel with unread", "]"),
		bind(actOpen, "enter", "open the thread or image", "enter"),
		bind(actFind, "/", findOrFilter, "/"),
		bind(actMenu, "space", "react, edit, delete, copy, …", "space"),
	},
	screenThread: {
		bind(actInsert, "i", "write a reply", "i"),
		bind(actAnswer, "a", "answer its decision or checkpoint", "a"),
		bind(actMaximize, "m", "maximize or restore", "m"),
		bind(actRun, "e", "run the message's commands", "e"),
		bind(actOpenAgent, "o", "open the agent", "o"),
		bind(actOpen, "enter", "open the image", "enter"),
		bind(actEscape, "esc", "close the thread", "esc"),
		bind(actMenu, "space", "react, edit, delete, copy, …", "space"),
	},
	screenComms: {
		bind(actInsert, "i", "write to Cody", "i"),
		bind(actAnswer, "a", "answer what waits on you", "a"),
		bind(actReply, "r", "reply to the message", "r"),
		bind(actNextUnread, "]", "next chat with unread", "]"),
		bind(actOpen, "enter", "open the mission, thread or image", "enter"),
		bind(actFind, "/", findOrFilter, "/"),
		bind(actMenu, "space", "run the mission, react, copy, …", "space"),
	},
	screenCommsMission: {
		bind(actInsert, "i", "write to the captain", "i"),
		bind(actAnswer, "a", "answer what waits on you", "a"),
		bind(actReply, "r", "reply to the message", "r"),
		bind(actMaximize, "m", "maximize or restore", "m"),
		bind(actOpenAgent, "o", "open the agent", "o"),
		bind(actOpen, "enter", "open the image", "enter"),
		bind(actEscape, "esc", "close the mission", "esc"),
		bind(actMenu, "space", "run or stop it, its channel, react, …", "space"),
	},
	screenNotes: {
		bind(actOpen, "enter", "open the message it came from", "enter"),
		bind(actEscape, "esc", "back to the chat", "esc"),
		bind(actMenu, "space", "remove the note", "space"),
	},
	screenInbox: {
		bind(actDone, "d", "done: drop it from the inbox", "d"),
		bind(actSnooze, "s", "snooze", "s"),
		bind(actReply, "r", "reply", "r"),
		bind(actAnswer, "a", "answer its decision or checkpoint", "a"),
		bind(actFind, "/", findOrFilter, "/"),
		bind(actMenu, "space", "mark read, filter, react, copy, …", "space"),
	},
	screenTags: {
		bind(actReply, "r", "reply", "r"),
		bind(actFind, "/", findOrFilter, "/"),
		bind(actMenu, "space", "watch, react, copy, …", "space"),
	},
	screenScheduled: {
		bind(actOpen, "enter", "cancel, edit, change time or repeat", "enter"),
		bind(actMenu, "space", "the same", "space"),
	},
	screenTasks: {
		bind(actLeft, "h l", "previous or next state", "h", "left"),
		unlisted(actRight, "l", "right"),
		bind(actFind, "/", "filter these tasks", "/"),
		bind(actMenu, "space", "open the thread", "space"),
	},
	screenTaskCard: {
		bind(actAnswer, "a", "accept, resume or unblock", "a"),
		bind(actDown, "j k", "scroll", "j", "down"),
		bind(actEscape, "esc", "close the task", "esc"),
		bind(actFind, "/", "filter the tasks", "/"),
		bind(actMenu, "space", "claim, release, retry, cancel, …", "space"),
	},
	screenBoard: {
		bind(actLeft, "h l", "previous or next lane", "h", "left"),
		unlisted(actRight, "l", "right"),
		bind(actAdvance, "s", "run: start, resume or reopen", "s"),
		bind(actAnswer, "a", "answer what waits on you", "a"),
		bind(actNew, "n", "new mission, written in $EDITOR", "n"),
		bind(actToggleDone, "d", "show or hide finished missions", "d"),
		bind(actOpenChat, "c", "open the chat", "c"),
		bind(actFind, "/", "find a mission by ticket or title", "/"),
		bind(actMenu, "space", "stop, cancel, brief, all repos", "space"),
	},
	screenMission: {
		bind(actAdvance, "s", "run: start, resume, retry or reopen", "s"),
		bind(actAnswer, "a", "answer what waits on you", "a"),
		bind(actModel, "m", "change the step's model", "m"),
		bind(actSpecEdits, "e", "spec edits with Cody", "e"),
		bind(actOpenAgent, "o", "open the agent", "o"),
		bind(actOpenChat, "c", "open the chat", "c"),
		bind(actDown, "j k", "step", "j", "down"),
		bind(actEscape, "esc", "back to the board", "esc"),
		bind(actFind, "/", "find a mission by ticket or title", "/"),
		bind(actMenu, "space", "stop, cancel, brief", "space"),
	},
	screenEdits: {
		bind(actAnswer, "a", "accept the edit or send it back", "a"),
		bind(actSpecEdits, "e", "ask Cody for a change", "e"),
		bind(actDown, "j k", "edit", "j", "down"),
		bind(actEscape, "esc", "back to the steps", "esc"),
		bind(actFind, "/", "find a mission by ticket or title", "/"),
	},
	screenClones: {
		bind(actLeft, "h l", "day", "h", "left"),
		unlisted(actRight, "l", "right"),
		bind(actWindow, "w", "today, 7 days or all", "w"),
		bind(actDown, "j k", "agent", "j", "down"),
		bind(actOpen, "enter", "open the day", "enter"),
	},
	screenClonesDay: {
		bind(actLeft, "h l", "the agent's turns", "h", "left"),
		unlisted(actRight, "l", "right"),
		bind(actZoomIn, "+ -", "zoom", "+", "="),
		unlisted(actZoomOut, "-"),
		bind(actOpenAgent, "o", "open the agent", "o"),
		bind(actWindow, "w", "today, 7 days or all", "w"),
		bind(actDown, "j k", "agent", "j", "down"),
		bind(actOpen, "enter", "unfold or fold finished agents", "enter"),
	},
	screenTickets: {
		bind(actToggleDone, "d", "finished or open tickets", "d"),
		bind(actFind, "/", "filter these tickets", "/"),
		bind(actMenu, "space", "copy its link", "space"),
	},
	screenTicket: {
		bind(actDown, "j k", "scroll", "j", "down"),
		bind(actEscape, "esc", "back to the tickets", "esc"),
		bind(actFind, "/", "filter the tickets", "/"),
		bind(actMenu, "space", "copy its link", "space"),
	},
	screenProjects: {
		bind(actNew, "n", "new project", "n"),
		bind(actMark, "x", "mark or unmark", "x"),
		bind(actOpen, "enter", "open; on a project, fold it", "enter"),
		bind(actMenu, "space", "archive, mark finished, import, …", "space"),
	},
}

var writingKeys = []Binding{
	bind(actNone, "enter", "send; with a list open, pick"),
	bind(actNone, "alt+enter", "new line; shift+enter too"),
	bind(actNone, "@ #", "complete a person or a channel"),
	bind(actNone, "ctrl+e", "edit the draft in $EDITOR"),
	bind(actNone, "/label k=v", "label the draft (k= removes)"),
	bind(actNone, "/attach PATH", "attach files"),
	bind(actNone, "/new PATH", "create a channel (--private)"),
	bind(actNone, "/later WHEN TEXT", "send later: 30m, 17:00, tomorrow 9:00"),
	bind(actNone, "/later every R", "repeat TEXT: 2h, day 17:00, weekday 9:00"),
}

type helpGroup struct {
	name string
	rows []Binding
}

func helpGroups(s screenID) []helpGroup {
	own := helpGroup{name: screenNames[s]}
	everywhere := helpGroup{name: "On every screen"}
	for _, b := range screenKeys[s] {
		if b.listed() {
			own.rows = append(own.rows, b)
		}
	}
	for _, b := range sharedKeys {
		if b.listed() && !slices.ContainsFunc(own.rows, func(o Binding) bool { return o.action == b.action }) {
			everywhere.rows = append(everywhere.rows, b)
		}
	}
	groups := []helpGroup{}
	if len(own.rows) > 0 {
		groups = append(groups, own)
	}
	groups = append(groups, everywhere)
	if s == screenChannel || s == screenThread || s == screenComms || s == screenCommsMission {
		groups = append(groups, helpGroup{"While writing", writingKeys})
	}
	return groups
}

func (m *Model) screen() screenID {
	switch m.focus {
	case PaneSidebar:
		if m.drawer() {
			return screenDrawer
		}
		return screenSidebar
	case PaneThread:
		if m.view.kind == entryTasks {
			return screenTaskCard
		}
		if m.commsMission() != "" {
			return screenCommsMission
		}
		return screenThread
	}
	switch m.view.kind {
	case entryInbox:
		return screenInbox
	case entryThreads, entryFollowThread:
		return screenTags
	case entryNotes:
		return screenNotes
	case entryScheduled:
		return screenScheduled
	case entryTasks:
		return screenTasks
	case entryProjects:
		return screenProjects
	case entryTickets:
		if _, ok := m.openTicket(); ok {
			return screenTicket
		}
		return screenTickets
	case entryMissions:
		if _, ok := m.openMission(); !ok {
			return screenBoard
		}
		if m.msn.edits {
			return screenEdits
		}
		return screenMission
	case entryClones:
		if _, on := m.clonesDay(); on {
			return screenClonesDay
		}
		return screenClones
	}
	if m.onComms() {
		return screenComms
	}
	return screenChannel
}

func keyFor(s screenID, act action) string {
	for _, b := range slices.Concat(screenKeys[s], sharedKeys) {
		if b.action == act {
			return b.Keys()[0]
		}
	}
	return ""
}

func resolve(s screenID, msg tea.KeyPressMsg) action {
	for _, b := range slices.Concat(screenKeys[s], sharedKeys) {
		if key.Matches(msg, b.Binding) {
			return b.action
		}
	}
	return actNone
}
