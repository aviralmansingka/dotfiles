package main

type p3opt struct {
	scope, cursor string
	archive       bool
	elsewhere     []Seg
	iw            int
}

func p3head(scope string, iw int) []Row {
	parent, child := "dotfiles", "Missions"
	if scope == "soc2" {
		parent, child = "Mohzi", "SOC2"
	}
	return []Row{
		R(right(L(sg(purp, "◆ "), sg(grey1, parent+" › "), bd(fg1, child), sg(grey1, " ▾")), L(bd(yelw, "^k"), sg("", " ")), iw)),
		R(cat(role("AVI", green), L(sg(fg0, " aviral")))),
	}
}

func p3side(o p3opt) []Row {
	iw := o.iw
	if iw == 0 {
		iw = sideW - 4
	}
	mk := func(id string, l Line, r []Seg) Row {
		row := R(right(l, r, iw))
		if id == o.cursor {
			row.bg = bg5
		}
		return row
	}
	ch := func(id, name string, r []Seg, bold bool) Row {
		st := sg(fg0, name)
		if bold {
			st = bd(fg1, name)
		}
		return mk(id, L(sg(grey1, "# "), st), r)
	}
	rows := []Row{
		mk("inbox", L(sg(fg0, " @ Inbox")), unread("3")),
		mk("tasks", L(sg(fg0, " ◉ Tasks")), L(sg(grey1, "5 "))),
		Blank(),
		mk("commander", L(sg(yelw, "★ "), sg(grey1, "# "), bd(fg1, "commander")), unread("1")),
		Blank(),
	}
	if o.archive {
		rows = append(rows,
			mk("hdr", L(sg(grey1, "◂ "), bd(fg1, "Archive"), sg(grey1, " · Missions")), L(sg(grey0, "5 "))),
			mk("f", L(sg(grey1, "/ "), sg(fg0, "filter"), sg(yelw, "▏")), nil),
			mk("a-comms", L(sg(grey0, "# holotable-comms")), L(sg(grey0, "today "))),
			mk("a-vault", L(sg(grey0, "# vault-ledger")), L(sg(grey0, "12 Dec "))),
			mk("a-pi", L(sg(grey0, "# pi-live-config")), L(sg(grey0, "3 Dec "))),
			mk("a-kitty", L(sg(grey0, "# kitty-images")), L(sg(grey0, "28 Nov "))),
			mk("a-rex", L(sg(grey0, "# rex-tabs")), L(sg(grey0, "2 Nov "))),
		)
	} else if o.scope == "soc2" {
		rows = append(rows,
			mk("hdr", L(sg(grey1, "▾ Channels")), nil),
			ch("soc2-ev", "soc2-evidence", unread("2"), true),
			ch("access", "access-review", L(sg(yelw, "◆ ")), false),
			ch("policies", "soc2-policies", L(sg(green, "✓ ")), false),
			Blank(),
			mk("arch", L(sg(grey1, "▸ "), sg(grey1, "Archive")), L(sg(grey0, "1 "))),
		)
	} else {
		rows = append(rows,
			mk("hdr", L(sg(grey1, "▾ Channels")), nil),
			ch("bus", "bus-store", unread("6"), true),
			ch("tracker", "tracker-sync", L(sg(green, "● ")), false),
			ch("comms", "holotable-comms", L(sg(green, "✓ ")), false),
			Blank(),
			mk("arch", L(sg(grey1, "▸ "), sg(grey1, "Archive")), L(sg(grey0, "4 "))),
		)
	}
	rows = append(rows, Blank(), mk("else", L(sg(grey1, "ELSEWHERE")), nil))
	if o.elsewhere != nil {
		rows = append(rows, mk("e1", L(sg(purp, "◆ "), sg(fg0, "Mohzi › SOC2")), o.elsewhere))
	} else if o.scope == "soc2" {
		rows = append(rows, mk("e1", L(sg(purp, "◆ "), sg(fg0, "dotfiles › Missions")), unread("6")))
	} else {
		rows = append(rows, mk("e1", L(sg(purp, "◆ "), sg(fg0, "Mohzi › SOC2")), unread("2")))
	}
	rows = append(rows, mk("e2", L(sg(purp, "◆ "), sg(grey1, "all projects")), L(sg(grey1, "^k "))))
	return rows
}

func busMain(w, h int) []string {
	rows := []Row{daySep("Today", w-2)}
	rows = append(rows, messages([]Msg{
		{badge: role("CAP", yelw), name: "captain-bus-store", via: "dotfiles › Missions", at: "08:30",
			body: []Line{T("S04 running: pgbus CAS on revision. Tests green locally, CI queued."), L(sg(fg0, "GitHub "), sg(blue, "dotfiles#905"), sg(fg0, " · branch claude/bus-store-s04"))}},
		{badge: role("T02", aqua), name: "trooper-bus-store-2", at: "08:44",
			body: []Line{T("Benchmarks: 1.8k claims/s on SQLite, 11k on Postgres. Report attached.")}},
	}, w-2)...)
	return mainPane(w, h, L(bd(fg1, "# bus-store")),
		L(sg(grey1, "dotfiles › Missions · "), sg(blue, "GitHub #905"), sg(grey1, " · m/dotfiles/bus-store · running S04/6")),
		rows, M("Message #bus-store"), false)
}

func p3screen(w, h int, o p3opt, focus bool, main func(int, int) []string, foot Line) []string {
	return hjoin(sidebar(sideW, h, p3head(o.scope, sideW-4), p3side(o), foot, focus), main(w-sideW, h))
}

func switcher(w int, query string, rowsSel string, create bool) []string {
	item := func(id string, ind string, glyph string, name, src string, r []Seg) Row {
		l := right(L(sg("", ind), bd(purp, glyph+" "), bd(fg1, name), sg(grey0, "  "+src)), r, w-4)
		if id == rowsSel {
			return Sel(l)
		}
		return R(l)
	}
	rows := []Row{
		R(L(sg(yelw, "› "), bd(fg1, query), sg(yelw, "▏"))),
		Sep(),
		item("all", "", "◈", "All projects", "everything, as today", unread("9")),
		item("dot", "", "◆", "dotfiles", "github repo", nil),
		item("mis", "  ", "◇", "Missions", "label mission", unread("6")),
		item("moh", "", "◆", "Mohzi", "linear team MOH", nil),
		item("soc", "  ", "◇", "SOC2", "linear project", unread("2")),
		item("home", "", "◆", "homelab", "github repo · 0 live", nil),
		Blank(),
		R(L(bd(green, "+ "), sg(fg0, "New project from GitHub or Linear…"))),
	}
	if query != "" {
		rows = []Row{
			R(L(sg(yelw, "› "), bd(fg1, query), sg(yelw, "▏"))),
			Sep(),
			item("soc", "", "◇", "Mohzi › SOC2", "linear project", unread("2")),
			Blank(),
			R(L(sg(grey1, "Not imported yet, from Linear:"))),
			Sel(L(bd(green, "+ "), bd(fg1, "Mohzi › SOC2 Type II"), sg(grey0, "  linear project · 4 issues"))),
			R(L(sg(green, "+ "), sg(fg0, "Mohzi › Security reviews"), sg(grey0, "  linear project · 9 issues"))),
		}
	}
	foot := hint("enter", "switch", "^n", "new", "e", "edit")
	if create {
		foot = hint("enter", "import", "tab", "parent")
	}
	return modalBox(w, L(bd(fg1, "Switch project")), rows, foot, aqua)
}

func p3import(w, h int) []string {
	base := p3screen(w, h, p3opt{scope: "missions", cursor: "bus"}, false, busMain, nil)
	rows := []Row{
		R(L(sg(grey1, "Linear project "), bd(fg1, "SOC2 Type II"), sg(grey1, " · team MOH · 4 issues"))),
		Blank(),
		R(L(sg(grey1, col("Inside", 10)), bd(purp, "◆ Mohzi"), sg(grey0, "  (its team is MOH)"))),
		R(L(sg(grey1, col("Name", 10)), bd(fg1, "SOC2 Type II"), sg(yelw, "▏"))),
		R(L(sg(grey1, col("Routes", 10)), sg(fg0, "issues in this Linear project"))),
		Blank(),
		R(L(sg(grey1, "The project is the tracker's: rename or close it in Linear"))),
		R(L(sg(grey1, "and holotable follows. Nothing is written to a config file."))),
		Blank(),
		R(cat(button("enter", "import", green), L(sp(1)), button("esc", "back", solid))),
	}
	return centered(base, modalBox(66, L(bd(fg1, "Import from Linear")), rows, nil, aqua), w, h)
}

func p3landed(w, h int) []string {
	base := p3screen(w, h, p3opt{scope: "missions", cursor: "bus", elsewhere: cat(L(bd(green, "+1 ")), unread("2"))}, false, busMain, nil)
	t := toast(70, L(bd(green, "+ "), bd(fg1, "#soc2-policies"), sg(fg0, " opened in "), bd(purp, "Mohzi › SOC2"), sg(grey1, " · "), bd(yelw, "^k"), sg(grey1, " to switch")))
	return overlayKeep(base, t, w-72, 1)
}

func p3archive(w, h int) []string {
	base := p3screen(w, h, p3opt{scope: "soc2", cursor: "policies"}, true, func(w, h int) []string { return soc2Main(w, h, false) }, nil)
	d := archiveDialog(66, "mohzi/soc2-policies", "Mohzi › SOC2", L(sg(green, "✓ "), sg(fg0, "Mission succeeded 1h ago · Linear MOH-214 Done")), false,
		[]Row{Blank(), R(L(sg(grey1, "[ ] "), sg(fg0, "also archive the Linear issue MOH-214"), sg(grey0, "  (space)")))})
	return centered(base, d, w, h)
}

func init() {
	protos["p3"] = []screen{
		{"scoped", func(w, h int) []string {
			return p3screen(w, h, p3opt{scope: "missions", cursor: "bus"}, true, busMain, hint("^k", "project", "A", "archive"))
		}},
		{"switcher", func(w, h int) []string {
			base := p3screen(w, h, p3opt{scope: "missions", cursor: "bus"}, false, busMain, nil)
			return overlay(base, switcher(64, "", "soc", false), (w-64)/2, 6)
		}},
		{"switcher-new", func(w, h int) []string {
			base := p3screen(w, h, p3opt{scope: "missions", cursor: "bus"}, false, busMain, nil)
			return overlay(base, switcher(64, "soc2", "", true), (w-64)/2, 6)
		}},
		{"import", p3import},
		{"archive-confirm", p3archive},
		{"archive-list", func(w, h int) []string {
			return p3screen(w, h, p3opt{scope: "missions", cursor: "a-vault", archive: true}, true, p1archivedMain, hint("A", "restore", "esc", "back"))
		}},
		{"landed", p3landed},
	}
	protos["p3-phone"] = []screen{
		{"scoped", p3phone},
		{"switcher", p3phoneSwitch},
	}
}

func p3phoneMain(w, h int) []string {
	rows := []Row{daySep("Today", w-2)}
	rows = append(rows, messages([]Msg{
		{badge: role("CAP", yelw), name: "captain-bus-store", at: "08:30",
			body: []Line{T("S04 running: pgbus CAS on"), T("revision. CI queued."), L(sg(blue, "dotfiles#905"))}},
		{badge: role("T02", aqua), name: "trooper-bus-store-2", at: "08:44",
			body: []Line{T("1.8k claims/s on SQLite,"), T("11k on Postgres.")}},
	}, w-2)...)
	return mainPane(w, h, right(cat(L(sg(fg1, "≡ ")), unread("9"), L(bd(fg1, " # bus-store"))), L(sg(grey1, "⌕ ")), w-4),
		L(sg(purp, "◆ "), sg(grey1, "dotfiles › "), bd(fg1, "Missions"), sg(grey1, " ▾  "), sg(grey0, "running S04/6")), rows, M("Message #bus-store"), false)
}

func p3phone(w, h int) []string { return p3phoneMain(w, h) }

func p3phoneSwitch(w, h int) []string {
	base := p3phoneMain(w, h)
	s := switcher(w, "", "soc", false)
	return overlay(base, s, 0, h-len(s))
}
