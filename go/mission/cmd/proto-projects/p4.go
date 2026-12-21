package main

type group struct {
	id, name, src string
	chans         []chanRow
	archived      int
	folded        bool
}

type chanRow struct {
	id, name string
	right    []Seg
	bold     bool
}

var groups = []group{
	{id: "missions", name: "Missions", src: "label", chans: []chanRow{
		{"bus", "bus-store", unread("6"), true},
		{"tracker", "tracker-sync", L(sg(green, "● ")), false},
		{"comms", "holotable-comms", L(sg(green, "✓ ")), false},
	}, archived: 3},
	{id: "soc2", name: "SOC2", src: "linear", chans: []chanRow{
		{"soc2-ev", "soc2-evidence", unread("2"), true},
		{"access", "access-review", L(sg(yelw, "◆ ")), false},
		{"policies", "soc2-policies", L(sg(green, "✓ ")), false},
		{"pentest", "pentest-scope", L(sg(grey1, "✕ ")), false},
	}, archived: 1},
	{id: "dotfiles", name: "dotfiles", src: "github", chans: []chanRow{
		{"nix", "nix-profiles", nil, false},
	}, archived: 1},
	{id: "mohzi", name: "Mohzi", src: "linear", chans: []chanRow{
		{"billing", "billing-webhooks", nil, false},
	}},
	{id: "homelab", name: "homelab", src: "github", archived: 2, folded: true},
}

func p4side(cursor string, iw int, hide map[string]bool) []Row {
	mk := func(id string, l Line, r []Seg) Row {
		row := R(right(l, r, iw))
		if id == cursor {
			row.bg = bg5
		}
		return row
	}
	rows := []Row{
		mk("inbox", L(sg(fg0, " @ Inbox")), unread("5")),
		mk("tasks", L(sg(fg0, " ◉ Tasks")), L(sg(grey1, "8 "))),
		mk("projects", L(sg(purp, " ▣ "), bd(fg1, "Projects")), L(sg(grey1, "5 "))),
		Blank(),
		mk("commander", L(sg(yelw, "★ "), sg(grey1, "# "), bd(fg1, "commander")), unread("1")),
		mk("general", L(sg(yelw, "★ "), sg(grey1, "# "), sg(fg0, "general")), nil),
	}
	for _, g := range groups {
		rows = append(rows, Blank())
		if g.folded {
			rows = append(rows, mk(g.id, L(sg(grey1, "▸ "), bd(purp, "◆ "), sg(fg0, g.name)), L(sg(grey0, itoa(g.archived)+" archived "))))
			continue
		}
		rows = append(rows, mk(g.id, L(sg(grey1, "▾ "), bd(purp, "◆ "), bd(fg1, g.name)), L(sg(grey0, g.src+" "))))
		for _, c := range g.chans {
			if hide[c.id] {
				continue
			}
			st := sg(fg0, c.name)
			if c.bold {
				st = bd(fg1, c.name)
			}
			rows = append(rows, mk(c.id, L(sg("", "  "), sg(grey1, "# "), st), c.right))
		}
		n := g.archived
		for id := range hide {
			for _, c := range g.chans {
				if c.id == id {
					n++
				}
			}
		}
		if n > 0 {
			rows = append(rows, mk(g.id+"-arch", L(sg("", "  "), sg(grey0, "▸ "+itoa(n)+" archived")), nil))
		}
	}
	return rows
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func p4screen(w, h int, cursor string, focusSide bool, hide map[string]bool, main func(int, int) []string, foot Line) []string {
	if foot == nil {
		foot = hint("A", "archive", "z", "fold")
	}
	return hjoin(sidebar(sideW, h, meHead(), p4side(cursor, sideW-4, hide), foot, focusSide), main(w-sideW, h))
}

type flatProj struct {
	id, name, kind, where, scope, live, arch, missions string
}

var flat = []flatProj{
	{"missions", "Missions", "github", "aviralmansingka/dotfiles", "label mission", "3", "3", "2 open · 12 done"},
	{"soc2", "SOC2", "linear", "team MOH", "project “SOC2 Type I”", "4", "1", "2 open · 4 done"},
	{"dotfiles", "dotfiles", "github", "aviralmansingka/dotfiles", "rest of the repo", "1", "1", "—"},
	{"mohzi", "Mohzi", "linear", "team MOH", "rest of the team", "1", "0", "1 open"},
	{"homelab", "homelab", "github", "aviralmansingka/homelab", "whole repo", "0", "2", "0 open · 2 done"},
}

func p4table(cursor string) []Row {
	rows := []Row{
		R(L(sg(grey1, "  "+col("PROJECT", 14)+col("SOURCE", 34)+col("SCOPE", 24)+col("LIVE", 6)+col("ARCHIVED", 10)+"MISSIONS"))),
		Sep(),
	}
	for _, p := range flat {
		scope := sg(fg0, col(p.scope, 24))
		if p.scope == "rest of the repo" || p.scope == "rest of the team" || p.scope == "whole repo" {
			scope = sg(grey1, col(p.scope, 24))
		}
		r := R(L(sg("", "  "), bd(purp, "◆ "), bd(fg1, col(p.name, 12)),
			sg(grey0, col(p.kind, 8)), sg(grey1, col(p.where, 26)), scope,
			bd(fg1, col(p.live, 6)), sg(grey0, col(p.arch, 10)), sg(fg0, p.missions)))
		if p.id == cursor {
			r.bg = bg5
		}
		rows = append(rows, r)
	}
	rows = append(rows, Blank(), R(L(sg("", "  "), bd(yelw, "+ "), sg(grey1, "New project"))))
	return rows
}

func p4list(w, h int) []string {
	body := p4table("missions")
	body = append(body, Blank(), Sep(), Blank(),
		R(L(bd(purp, "◆ Missions"), sg(grey1, "  GitHub aviralmansingka/dotfiles · issues labelled "), bd(fg1, "mission"))),
		R(L(sg(grey1, "  shares the repo with "), bd(purp, "◆ dotfiles"), sg(grey1, ", which gets every other issue"))),
		Blank(),
		R(L(sg(grey1, col("LIVE", 52)), sg(grey1, "ARCHIVED"))),
		R(L(sg(grey1, "# "), bd(fg1, col("bus-store", 20)), sg(green, "● "), sg(fg0, col("running S04/6", 28)), sg(grey0, "# vault-ledger       ✓ 12 Dec"))),
		R(L(sg(grey1, "# "), sg(fg0, col("tracker-sync", 20)), sg(green, "● "), sg(fg0, col("running S01/3", 28)), sg(grey0, "# pi-live-config     ✓ 3 Dec"))),
		R(L(sg(grey1, "# "), sg(fg0, col("holotable-comms", 20)), sg(green, "✓ "), sg(fg0, col("succeeded 2d ago", 28)), sg(grey0, "# kitty-images       ✓ 28 Nov"))),
		Blank(),
		R(hint("enter", "open project", "+", "new", "e", "edit", "J/K", "reorder")),
	)
	return mainPane(w, h, L(bd(purp, "▣ "), bd(fg1, "Projects")), M("5 projects · 9 live channels · 7 archived · same order as the sidebar"), body, nil, true)
}

func p4page(w, h int, tab string, marked map[string]bool, cursor string) []string {
	mk := func(id, name, status, sc, last string) Row {
		box := "  "
		if marked != nil {
			box = "○ "
			if marked[id] {
				box = "● "
			}
		}
		bf := grey1
		if marked != nil && marked[id] {
			bf = orng
		}
		r := R(L(sg(bf, box), sg(grey1, "# "), bd(fg1, col(name, 22)), sg(sc, col(status, 30)), sg(grey0, last)))
		if id == cursor {
			r.bg = bg5
		}
		return r
	}
	arch := func(id, name, status, when string) Row {
		r := R(L(sg("", "  "), sg(grey0, "# "), sg(grey2, col(name, 22)), sg(grey1, col(status, 30)), sg(grey0, when)))
		if id == cursor {
			r.bg = bg5
		}
		return r
	}
	tabs := func(active string) Line {
		var l Line
		names := []string{"Live 3", "Archived 3", "Missions 14", "Routing"}
		if active == "Archived" {
			names = []string{"Live 2", "Archived 4", "Missions 14", "Routing"}
		}
		for _, t := range names {
			if t[:3] == active[:3] {
				l = append(l, cat(tag(solid, fg1, " "+t+" "), L(sp(2)))...)
			} else {
				l = append(l, sg(grey1, " "+t+"   "))
			}
		}
		return l
	}
	body := []Row{
		R(L(sg(grey1, "Source    "), sg(fg0, "GitHub "), bd(fg1, "aviralmansingka/dotfiles"), sg(grey1, " · issues labelled "), bd(fg1, "mission"))),
		R(L(sg(grey1, "Shares    "), sg(fg0, "the repo with "), bd(purp, "◆ dotfiles"), sg(grey1, " · a labelled issue lands here, the rest there"))),
		R(L(sg(grey1, "Checkout  "), sg(fg0, "homelab:/srv/dotfiles · worktrees per mission"))),
		Blank(),
		R(tabs(tab)),
		Sep(),
	}
	if tab == "Live" {
		body = append(body,
			mk("bus", "bus-store", "● running S04/6", green, "6 unread · 08:44"),
			mk("tracker", "tracker-sync", "● running S01/3", green, "07:10"),
			mk("comms", "holotable-comms", "✓ succeeded 2d ago", green, "#841 closed"),
			Blank(),
		)
		if marked != nil {
			body = append(body, R(L(sg(orng, "1 marked · "), bd(yelw, "A"), sg(grey1, " archive marked · "), bd(yelw, "space"), sg(grey1, " mark · "), bd(yelw, "X"), sg(grey1, " mark all finished"))))
		} else {
			body = append(body, R(L(sg(grey1, "1 finished mission still has a live channel · "), bd(yelw, "X"), sg(grey1, " marks it"))))
		}
	} else {
		body = append(body,
			arch("a-comms", "holotable-comms", "✓ succeeded · 52 messages", "archived just now"),
			arch("a-vault", "vault-ledger", "✓ succeeded · 214 messages", "archived 12 Dec"),
			arch("a-pi", "pi-live-config", "✓ succeeded · 96 messages", "archived 3 Dec"),
			arch("a-kitty", "kitty-images", "✕ canceled · 31 messages", "archived 28 Nov"),
			Blank(),
			R(hint("enter", "read (read-only)", "A", "restore to Live", "/", "search history")),
		)
	}
	sub := "github · label mission · 3 live · 3 archived · 14 missions"
	if tab == "Archived" {
		sub = "github · label mission · 2 live · 4 archived · 14 missions"
	}
	return mainPane(w, h, L(sg(purp, "▣ Projects › "), bd(fg1, "◆ Missions")), M(sub), body, nil, true)
}

func p4bulk(w, h int) []string {
	base := p4screen(w, h, "projects", false, nil, func(w, h int) []string {
		return p4page(w, h, "Live", map[string]bool{"comms": true}, "comms")
	}, nil)
	rows := []Row{
		R(L(sg(purp, "◆ Missions"), sg(grey1, " · m/dotfiles/holotable-comms"))),
		R(L(sg(green, "✓ "), sg(fg0, "Mission succeeded 2d ago · GitHub #841 closed"))),
		Blank(),
		R(L(sg(grey1, "• "), sg(fg0, "Leaves the sidebar; moves to the "), bd(fg1, "Archived"), sg(fg0, " tab"))),
		R(L(sg(grey1, "• "), sg(fg0, "History kept read-only, still searchable"))),
		R(L(sg(grey1, "• "), sg(fg0, "Crew sessions stop; their Rex tabs close"))),
		R(L(sg(grey1, "• "), sg(fg0, "The GitHub issue is left as it is"))),
		R(L(sg(grey1, "• "), bd(yelw, "A"), sg(fg0, " on the Archived tab restores it"))),
		Blank(),
		R(cat(button("y", "archive", orng), L(sp(1)), button("esc", "keep it", solid))),
	}
	return centered(base, modalBox(62, L(bd(orng, "Archive "), bd(fg1, "#holotable-comms"), bd(orng, "?")), rows, nil, orng), w, h)
}

func p4new(w, h int) []string {
	opt := func(sel bool, name, desc string) Row {
		if sel {
			return Sel(L(bd(green, "● "), bd(fg1, col(name, 16)), sg(fg0, desc)))
		}
		return R(L(sg(grey1, "○ "), sg(fg0, col(name, 16)), sg(grey1, desc)))
	}
	body := []Row{
		R(L(sg(grey1, "1 Name  "), sg(grey0, "› "), sg(grey1, "2 Source"), sg(grey0, " › "), bd(yelw, "3 Scope"))),
		Blank(),
		R(L(sg(grey1, "Name     "), bd(fg1, "Missions"))),
		R(L(sg(grey1, "Source   "), sg(fg0, "GitHub "), bd(fg1, "aviralmansingka/dotfiles"))),
		Blank(),
		R(L(bd(fg1, "Which of the repo's missions belong to Missions?"))),
		Blank(),
		opt(false, "Whole repo", "every mission issue in the repo"),
		opt(true, "Label", "issues labelled  ▐mission▌   (15 issues)"),
		opt(false, "Path", "missions whose steps touch a path, e.g. go/mission/"),
		Blank(),
		Fill(L(sg(orng, "! "), bd(purp, "◆ dotfiles"), sg(fg0, " already has this repo. Missions takes the labelled issues;")), bg3),
		Fill(L(sg("", "  "), sg(fg0, "dotfiles keeps the rest. Both stay top-level projects.")), bg3),
		Blank(),
		R(cat(button("enter", "create", green), L(sp(1)), button("shift-tab", "back", solid), L(sp(1)), button("esc", "cancel", solid))),
	}
	return p4screen(w, h, "projects", false, nil, func(w, h int) []string {
		return mainPane(w, h, L(sg(purp, "▣ Projects › "), bd(fg1, "New project")), M("step 3 of 3 · saved to the bus project table"), body, nil, true)
	}, nil)
}

func p4routing(w, h int) []string {
	body := []Row{
		R(L(bd(fg1, "Where a new mission channel lands"), sg(grey1, " · the narrowest scope wins, so order is automatic"))),
		Blank(),
		R(L(sg(grey1, col("PROJECT", 16)+col("SOURCE", 34)+col("SCOPE", 26)+"HITS"))),
		Sep(),
		R(L(bd(purp, col("◆ Missions", 16)), sg(grey1, col("github  aviralmansingka/dotfiles", 34)), sg(fg0, col("label mission", 26)), sg(grey1, "15"))),
		R(L(bd(purp, col("◆ SOC2", 16)), sg(grey1, col("linear  team MOH", 34)), sg(fg0, col("project “SOC2 Type I”", 26)), sg(grey1, "6"))),
		R(L(bd(purp, col("◆ dotfiles", 16)), sg(grey1, col("github  aviralmansingka/dotfiles", 34)), sg(grey1, col("rest of the repo", 26)), sg(grey1, "1"))),
		R(L(bd(purp, col("◆ Mohzi", 16)), sg(grey1, col("linear  team MOH", 34)), sg(grey1, col("rest of the team", 26)), sg(grey1, "1"))),
		R(L(bd(purp, col("◆ homelab", 16)), sg(grey1, col("github  aviralmansingka/homelab", 34)), sg(grey1, col("whole repo", 26)), sg(grey1, "2"))),
		R(L(bd(orng, col("◌ Unfiled", 16)), sg(grey1, col("anything else", 34)), sg(grey1, col("", 26)), sg(grey1, "0"))),
		Blank(),
		Sep(),
		R(L(bd(fg1, "Just landed"))),
		Blank(),
		Fill(L(bd(green, "+ "), bd(fg1, col("m/dotfiles/tracker-sync", 28)), sg(grey1, col("dotfiles#912 · labels mission, area:bus", 42)), sg(grey1, "→ "), bd(purp, "◆ Missions")), bg3),
		R(L(sg("", "  "), sg(fg0, col("m/dotfiles/nix-profiles", 28)), sg(grey1, col("dotfiles#880 · label area:nix", 42)), sg(grey1, "→ "), bd(purp, "◆ dotfiles"))),
		R(L(sg("", "  "), sg(fg0, col("m/mohzi/soc2-policies", 28)), sg(grey1, col("MOH-214 · project SOC2 Type I", 42)), sg(grey1, "→ "), bd(purp, "◆ SOC2"))),
		Blank(),
		R(hint(">", "move a channel to another project", "t", "test a handle")),
	}
	return p4screen(w, h, "projects", false, nil, func(w, h int) []string {
		return mainPane(w, h, L(sg(purp, "▣ Projects › "), bd(fg1, "Routing")), M("filed when Cody creates the mission · you can move one by hand"), body, nil, true)
	}, nil)
}

func p4phone(w, h int) []string {
	head := []Row{R(right(L(bd(fg1, "≡ holotable")), L(sg(grey1, "esc ")), w-4))}
	return sidebar(w, h, head, p4side("missions", w-4, nil), hint("A", "archive", "z", "fold"), true)
}

func p4phonePage(w, h int) []string {
	rows := []Row{
		R(L(sg(grey1, "GitHub dotfiles · label "), bd(fg1, "mission"))),
		R(L(sg(grey1, "shares the repo with "), bd(purp, "◆ dotfiles"))),
		Blank(),
		R(cat(tag(solid, fg1, " Live 3 "), L(sg(grey1, "  Archived 3  Missions")))),
		Sep(),
		Sel(L(sg(grey1, "# "), bd(fg1, "bus-store"))),
		Sel(L(sg("", "  "), sg(green, "● "), sg(fg0, "running S04/6 · 6 unread"))),
		Blank(),
		R(L(sg(grey1, "# "), bd(fg1, "tracker-sync"))),
		R(L(sg("", "  "), sg(green, "● "), sg(fg0, "running S01/3"))),
		Blank(),
		R(L(sg(grey1, "# "), bd(fg1, "holotable-comms"))),
		R(L(sg("", "  "), sg(green, "✓ "), sg(fg0, "succeeded 2d ago · "), bd(yelw, "A"), sg(grey1, " archive"))),
	}
	return mainPane(w, h, right(cat(L(sg(fg1, "≡ ")), unread("9"), L(bd(fg1, " ◆ Missions"))), L(sg(grey1, "⌕ ")), w-4),
		M("project · 3 live · 3 archived"), rows, nil, true)
}

func init() {
	protos["p4"] = []screen{
		{"list", func(w, h int) []string { return p4screen(w, h, "projects", false, nil, p4list, nil) }},
		{"page", func(w, h int) []string {
			return p4screen(w, h, "projects", false, nil, func(w, h int) []string { return p4page(w, h, "Live", nil, "bus") }, nil)
		}},
		{"archive", p4bulk},
		{"archived-tab", func(w, h int) []string {
			hide := map[string]bool{"comms": true}
			return p4screen(w, h, "missions-arch", false, hide, func(w, h int) []string { return p4page(w, h, "Archived", nil, "a-vault") }, nil)
		}},
		{"new", p4new},
		{"routing", p4routing},
	}
	protos["p4-phone"] = []screen{
		{"drawer", p4phone},
		{"page", p4phonePage},
	}
}
