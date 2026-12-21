package main

type p1opt struct {
	cursor       string
	openArchived bool
	landed       bool
	archivedComm bool
	unfiled      bool
	iw           int
}

func p1side(o p1opt) []Row {
	iw := o.iw
	if iw == 0 {
		iw = sideW - 3
	}
	mk := func(id string, l Line, r []Seg) Row {
		row := R(right(l, r, iw-1))
		if id == o.cursor {
			row.bg = bg5
		}
		return row
	}
	ch := func(id, ind, name string, r []Seg, bold bool) Row {
		st := sg(fg0, name)
		if bold {
			st = bd(fg1, name)
		}
		return mk(id, L(sg("", ind), sg(grey1, "# "), st), r)
	}
	proj := func(id, ind, glyph, name, src string) Row {
		return mk(id, L(sg("", ind), sg(grey1, "▾ "), bd(purp, glyph+" "), bd(fg1, name)), L(sg(grey0, src)))
	}
	rows := []Row{
		mk("inbox", L(sg(fg0, " @ Inbox")), unread("5")),
		mk("tasks", L(sg(fg0, " ◉ Tasks")), L(sg(grey1, "8 "))),
		Blank(),
		mk("commander", L(sg(yelw, "★ "), sg(grey1, "# "), bd(fg1, "commander")), unread("1")),
		mk("general", L(sg(yelw, "★ "), sg(grey1, "# "), sg(fg0, "general")), nil),
		Blank(),
		mk("hdr", L(sg(grey1, "PROJECTS")), L(bd(yelw, "+"), sg(grey1, " new "))),
		proj("dotfiles", "", "◆", "dotfiles", "github "),
		ch("nix", "  ", "nix-profiles", nil, false),
		proj("missions", "  ", "◇", "Missions", "label "),
	}
	if !o.archivedComm {
		rows = append(rows, ch("comms", "    ", "holotable-comms", L(sg(green, "✓ ")), false))
	}
	rows = append(rows,
		ch("bus", "    ", "bus-store", unread("6"), true),
		ch("tracker", "    ", "tracker-sync", L(sg(green, "● ")), false),
	)
	if o.openArchived {
		rows = append(rows, mk("arch", L(sg("", "    "), sg(grey1, "▾ "), sg(grey1, "4 archived")), L(bd(yelw, "A"), sg(grey1, " restore "))))
		if o.archivedComm {
			rows = append(rows, mk("a-comms", L(sg("", "      "), sg(grey0, "# holotable-comms")), L(sg(grey0, "now "))))
		}
		rows = append(rows,
			mk("a-vault", L(sg("", "      "), sg(grey0, "# vault-ledger")), L(sg(grey0, "12 Dec "))),
			mk("a-pi", L(sg("", "      "), sg(grey0, "# pi-live-config")), L(sg(grey0, "3 Dec "))),
			mk("a-kitty", L(sg("", "      "), sg(grey0, "# kitty-images")), L(sg(grey0, "28 Nov "))),
		)
	} else {
		n := "3 archived"
		if o.archivedComm {
			n = "4 archived"
		}
		rows = append(rows, mk("arch", L(sg("", "    "), sg(grey0, "▸ "+n)), nil))
	}
	rows = append(rows,
		proj("mohzi", "", "◆", "Mohzi", "linear "),
		ch("billing", "  ", "billing-webhooks", nil, false),
		proj("soc2", "  ", "◇", "SOC2", "linear "),
	)
	if o.landed {
		rows = append(rows, mk("policies", L(sg("", "    "), sg(green, "+ "), bd(fg1, "soc2-policies")), L(bd(green, "new "))))
	}
	rows = append(rows,
		ch("soc2-ev", "    ", "soc2-evidence", unread("2"), true),
		ch("access", "    ", "access-review", L(sg(yelw, "◆ ")), false),
		mk("arch2", L(sg("", "    "), sg(grey0, "▸ 1 archived")), nil),
		mk("homelab", L(sg(grey1, "▸ "), bd(purp, "◆ "), sg(fg0, "homelab")), L(sg(grey0, "2 archived "))),
	)
	if o.unfiled {
		rows = append(rows, Blank(), mk("unfiled", L(sg(orng, "◌ "), sg(fg0, "Unfiled")), unread("1")))
	}
	return rows
}

func p1screen(w, h int, o p1opt, focusSide bool, main func(int, int) []string, foot Line) []string {
	side := sidebar(sideW, h, meHead(), p1side(o), foot, focusSide)
	return hjoin(side, main(w-sideW, h))
}

func p1archivedMain(w, h int) []string {
	rows := []Row{daySep("Fri 12 Dec", w-2)}
	rows = append(rows, messages([]Msg{
		{badge: role("CAP", yelw), name: "captain-vault-ledger", via: "dotfiles › Missions", at: "11:40",
			body: []Line{T("Mission succeeded. The vault ledger now mirrors to GitHub on every write.")}},
		{badge: role("AVI", green), name: "aviral", at: "11:52", body: []Line{T("Ship it. Archiving.")}},
	}, w-2)...)
	rows = append(rows, Blank(), R(L(sg(line, "──────── "), sg(grey1, "archived by aviral · 12 Dec 11:53 · 214 messages kept, read-only"), sg(line, " ────────"))))
	return mainPane(w, h, L(bd(grey1, "# vault-ledger"), sg(grey0, "  archived")),
		L(sg(grey1, "dotfiles › Missions · "), sg(blue, "GitHub #774"), sg(grey1, " closed · m/dotfiles/vault-ledger")),
		rows, L(sg(grey0, "Archived: read-only. "), bd(yelw, "A"), sg(grey0, " restores it to dotfiles › Missions")), false)
}

func p1landedMain(w, h int) []string {
	rows := []Row{daySep("Today", w-2)}
	rows = append(rows, messages([]Msg{
		{badge: role("AVI", green), name: "aviral", at: "10:02", body: []Line{T("Cody, start a mission for the SOC2 policy drafts. Linear MOH-214.")}},
		{badge: role("COM", orng), name: "commander", via: "Cody", at: "10:03", body: []Line{
			L(sg(fg0, "Created "), bd(fg1, "m/mohzi/soc2-policies"), sg(fg0, " from "), sg(blue, "MOH-214"), sg(fg0, ".")),
			L(sg(fg0, "Filed under "), bd(purp, "Mohzi › SOC2"), sg(grey1, "  (MOH-214 is in Linear project “SOC2 Type I”)")),
		}},
		{badge: role("COM", orng), name: "commander", via: "Cody", at: "10:05", body: []Line{
			L(sg(fg0, "Created "), bd(fg1, "m/mohzi/okta-scim"), sg(fg0, " from "), sg(blue, "MOH-220"), sg(fg0, ".")),
			L(sg(orng, "No project matched"), sg(grey1, " (team MOH, no project). It is in "), bd(orng, "◌ Unfiled"), sg(grey1, "; "), bd(yelw, ">"), sg(grey1, " on its row moves it.")),
		}},
	}, w-2)...)
	return mainPane(w, h, L(bd(fg1, "# commander")), M("chat with Cody · global"), rows, M("Message #commander"), false)
}

func p1NewProject(w, h int) []string {
	base := p1screen(w, h, p1opt{cursor: "hdr"}, true, func(w, h int) []string { return soc2Main(w, h, false) }, nil)
	field := func(label string, v Line, focus bool) Row {
		l := cat(L(sg(grey1, padTo(label, 11))), v)
		if focus {
			return Fill(l, bg3)
		}
		return R(l)
	}
	mw := 74
	rows := []Row{
		field("Name", L(bd(fg1, "SOC2"), sg(yelw, "▏")), false),
		field("Inside", L(sg(purp, "◆ "), sg(fg0, "Mohzi"), sg(grey0, "   (empty for a top-level project)")), false),
		Blank(),
		field("Source", L(sg(grey1, "○ GitHub repo   ○ GitHub label   ○ path   "), bd(green, "● Linear project")), true),
		field("", L(sg(grey1, "  team "), bd(fg1, "MOH"), sg(grey1, " · project "), bd(fg1, "SOC2 Type I"), sg(grey1, "  (6 issues, 2 with mission)")), false),
		Blank(),
		field("Routes", L(sg(fg0, "a mission whose issue is in "), bd(fg1, "SOC2 Type I"), sg(fg0, " lands here")), false),
		field("Checkout", L(sg(fg0, "inherits Mohzi: "), sg(grey1, "homelab:/srv/mohzi")), false),
		Blank(),
		R(L(sg(grey1, "Saved to "), sg(green, "~/.config/mission/projects.toml"), sg(grey1, " under [mohzi.soc2]"))),
		Blank(),
		R(cat(button("enter", "create", green), L(sp(1)), button("tab", "next field", solid), L(sp(1)), button("esc", "cancel", solid))),
	}
	return centered(base, modalBox(mw, L(bd(fg1, "New project")), rows, nil, aqua), w, h)
}

func padTo(s string, n int) string {
	for len(s) < n {
		s += " "
	}
	return s
}

func archiveDialog(mw int, name, where string, status Line, warn bool, extra []Row) []string {
	rows := []Row{
		R(L(sg(purp, where), sg(grey1, " · "), sg(grey1, "m/"+name))),
		R(status),
		Blank(),
		R(L(sg(grey1, "• "), sg(fg0, "Moves under the project's "), bd(fg1, "archived"))),
		R(L(sg(grey1, "• "), sg(fg0, "History kept read-only, still searchable"))),
		R(L(sg(grey1, "• "), sg(fg0, "Crew sessions stop; their Rex tabs close"))),
		R(L(sg(grey1, "• "), bd(yelw, "A"), sg(fg0, " on the archived row restores it"))),
	}
	rows = append(rows, extra...)
	rows = append(rows, Blank(), R(cat(button("y", "archive", orng), L(sp(1)), button("esc", "keep it", solid))))
	_ = warn
	return modalBox(mw, L(bd(orng, "Archive "), bd(fg1, "#"+lastSeg(name)), bd(orng, "?")), rows, nil, orng)
}

func lastSeg(s string) string {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return s[i+1:]
		}
	}
	return s
}

func init() {
	sideFoot := hint("A", "archive", "+", "project")
	protos["p1"] = []screen{
		{"tree", func(w, h int) []string {
			return p1screen(w, h, p1opt{cursor: "soc2-ev"}, true, func(w, h int) []string { return soc2Main(w, h, false) }, sideFoot)
		}},
		{"new-project", p1NewProject},
		{"archive-confirm", func(w, h int) []string {
			base := p1screen(w, h, p1opt{cursor: "comms"}, true, commsMain, sideFoot)
			d := archiveDialog(64, "dotfiles/holotable-comms", "dotfiles › Missions", L(sg(green, "✓ "), sg(fg0, "Mission succeeded 2d ago · GitHub #841 closed")), false, nil)
			return centered(base, d, w, h)
		}},
		{"archived", func(w, h int) []string {
			return p1screen(w, h, p1opt{cursor: "a-vault", openArchived: true, archivedComm: true}, true, p1archivedMain, hint("A", "restore", "enter", "read"))
		}},
		{"landed", func(w, h int) []string {
			return p1screen(w, h, p1opt{cursor: "commander", landed: true, unfiled: true, archivedComm: true}, false, p1landedMain, sideFoot)
		}},
	}
	protos["p1-phone"] = []screen{
		{"drawer", p1phone},
		{"archive", p1phoneArchive},
	}
}

func p1phone(w, h int) []string {
	o := p1opt{cursor: "access", iw: w - 3}
	head := []Row{R(right(L(bd(fg1, "≡ Projects")), L(sg(grey1, "esc ")), w-4))}
	side := sidebar(w, h, head, p1side(o), hint("A", "archive", "+", "project"), true)
	return side
}

func p1phoneArchive(w, h int) []string {
	base := p1phone(w, h)
	d := archiveDialog(w-4, "mohzi/access-review", "Mohzi › SOC2", L(sg(yelw, "◆ "), sg(fg0, "Checkpoint C01 waiting on you")), true,
		[]Row{Blank(), R(L(bd(orng, "! "), sg(orng, "Still running (S03 of 5): archiving cancels it")))})
	return overlay(base, d, 2, h-len(d)-1)
}
