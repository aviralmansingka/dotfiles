package main

type archRow struct{ name, status, when string }

var archOf = map[string][]archRow{
	"missions": {{"vault-ledger", "✓", "12 Dec"}, {"pi-live-config", "✓", "3 Dec"}, {"kitty-images", "✕", "28 Nov"}},
	"soc2":     {{"vendor-inventory", "✓", "3 Dec"}},
	"dotfiles": {{"zsh-startup", "✓", "20 Nov"}},
	"homelab":  {{"ec2-bringup", "✓", "1 Dec"}, {"k3s-upgrade", "✓", "14 Nov"}},
}

func p5side(cursor string, iw int, show bool, hide map[string]bool) []Row {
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
	if show {
		rows = append(rows, Blank(), R(right(L(sg(orng, " ◌ archived shown")), L(bd(yelw, "."), sg(grey1, " hides ")), iw)))
	}
	for _, g := range groups {
		live := 0
		for _, c := range g.chans {
			if !hide[c.id] {
				live++
			}
		}
		arch := archOf[g.id]
		if hide != nil {
			for _, c := range g.chans {
				if hide[c.id] {
					arch = append([]archRow{{c.name, "✓", "now"}}, arch...)
				}
			}
		}
		if live == 0 && !show {
			continue
		}
		rows = append(rows, Blank(), mk(g.id, L(sg(grey1, "▾ "), bd(purp, "◆ "), bd(fg1, g.name)), L(sg(grey0, g.src+" "))))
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
		if show {
			for _, a := range arch {
				rows = append(rows, mk("a-"+a.name, L(sg("", "  "), sg(grey0, "◌ "+a.name)), L(sg(grey0, a.when+" "))))
			}
		}
	}
	return rows
}

func p5foot(show bool) Line {
	if show {
		return hint("A", "restore", ".", "hide archived")
	}
	return hint("A", "archive", ".", "show archived")
}

func p5screen(w, h int, cursor string, focus, show bool, hide map[string]bool, main func(int, int) []string) []string {
	return hjoin(sidebar(sideW, h, meHead(), p5side(cursor, sideW-4, show, hide), p5foot(show), focus), main(w-sideW, h))
}

func p5table(cursor string, show bool) []Row {
	head := "  " + col("PROJECT", 14) + col("SOURCE", 34) + col("SCOPE", 24) + col("LIVE", 6)
	if show {
		head += col("ARCHIVED", 10)
	}
	rows := []Row{R(L(sg(grey1, head+"MISSIONS"))), Sep()}
	for _, p := range flat {
		scope := sg(fg0, col(p.scope, 24))
		if p.scope == "rest of the repo" || p.scope == "rest of the team" || p.scope == "whole repo" {
			scope = sg(grey1, col(p.scope, 24))
		}
		name := bd(fg1, col(p.name, 12))
		if p.live == "0" {
			name = sg(grey1, col(p.name, 12))
		}
		l := L(sg("", "  "), bd(purp, "◆ "), name, sg(grey0, col(p.kind, 8)), sg(grey1, col(p.where, 26)), scope, bd(fg1, col(p.live, 6)))
		if show {
			l = append(l, sg(grey0, col(p.arch, 10)))
		}
		l = append(l, sg(fg0, p.missions))
		r := R(l)
		if p.id == cursor {
			r.bg = bg5
		}
		rows = append(rows, r)
	}
	return append(rows, Blank(), R(L(sg("", "  "), bd(yelw, "+ "), sg(grey1, "New project"))))
}

func p5list(show bool) func(w, h int) []string {
	return func(w, h int) []string {
		body := p5table("missions", show)
		body = append(body, Blank(), Sep(), Blank(),
			R(L(bd(purp, "◆ Missions"), sg(grey1, "  GitHub aviralmansingka/dotfiles · issues labelled "), bd(fg1, "mission"))),
			R(L(sg(grey1, "  shares the repo with "), bd(purp, "◆ dotfiles"), sg(grey1, ", which gets every other issue"))),
			Blank(),
			R(L(sg(grey1, "# "), bd(fg1, col("bus-store", 20)), sg(green, "● "), sg(fg0, "running S04/6"))),
			R(L(sg(grey1, "# "), sg(fg0, col("tracker-sync", 20)), sg(green, "● "), sg(fg0, "running S01/3"))),
			R(L(sg(grey1, "# "), sg(fg0, col("holotable-comms", 20)), sg(green, "✓ "), sg(fg0, "succeeded 2d ago"))),
		)
		if show {
			for _, a := range archOf["missions"] {
				body = append(body, R(L(sg(grey0, "◌ "), sg(grey0, col(a.name, 20)), sg(grey0, a.status+" archived "+a.when))))
			}
		}
		body = append(body, Blank(), R(hint("enter", "open project", "+", "new", "e", "edit", ".", "archived")))
		sub := "5 projects · 9 live channels"
		if show {
			sub = "5 projects · 9 live channels · 9 archived, shown"
		}
		return mainPane(w, h, L(bd(purp, "▣ "), bd(fg1, "Projects")), M(sub), body, nil, true)
	}
}

func p5page(show bool, marked map[string]bool, cursor string, hide map[string]bool) func(w, h int) []string {
	return func(w, h int) []string {
		mk := func(id, name, status, sc, last string) Row {
			box := "  "
			if marked != nil {
				box = "○ "
				if marked[id] {
					box = "● "
				}
			}
			bf := grey1
			if marked[id] {
				bf = orng
			}
			r := R(L(sg(bf, box), sg(grey1, "# "), bd(fg1, col(name, 22)), sg(sc, col(status, 30)), sg(grey0, last)))
			if id == cursor {
				r.bg = bg5
			}
			return r
		}
		body := []Row{
			R(L(sg(grey1, "Source    "), sg(fg0, "GitHub "), bd(fg1, "aviralmansingka/dotfiles"), sg(grey1, " · issues labelled "), bd(fg1, "mission"))),
			R(L(sg(grey1, "Shares    "), sg(fg0, "the repo with "), bd(purp, "◆ dotfiles"), sg(grey1, " · a labelled issue lands here, the rest there"))),
			R(L(sg(grey1, "Checkout  "), sg(fg0, "homelab:/srv/dotfiles · worktrees per mission"))),
			Blank(),
			R(cat(tag(solid, fg1, " Channels "), L(sg(grey1, "   Missions 14   Routing")))),
			Sep(),
			mk("bus", "bus-store", "● running S04/6", green, "6 unread · 08:44"),
			mk("tracker", "tracker-sync", "● running S01/3", green, "07:10"),
		}
		if !hide["comms"] {
			body = append(body, mk("comms", "holotable-comms", "✓ succeeded 2d ago", green, "#841 closed"))
		}
		if show {
			body = append(body, Blank(), R(L(sg(line, "── "), sg(orng, "◌ archived"), sg(line, " ──────────────────────────────────────────"))))
			arch := archOf["missions"]
			if hide["comms"] {
				arch = append([]archRow{{"holotable-comms", "✓", "just now"}}, arch...)
			}
			for _, a := range arch {
				r := R(L(sg("", "  "), sg(grey0, "◌ "), sg(grey2, col(a.name, 22)), sg(grey1, col(a.status+" read-only", 30)), sg(grey0, "archived "+a.when)))
				if "a-"+a.name == cursor {
					r.bg = bg5
				}
				body = append(body, r)
			}
			body = append(body, Blank(), R(hint("enter", "read", "A", "restore", ".", "hide archived")))
		} else {
			body = append(body, Blank())
			if marked != nil {
				body = append(body, R(L(sg(orng, "1 marked · "), bd(yelw, "A"), sg(grey1, " archive marked · "), bd(yelw, "space"), sg(grey1, " mark · "), bd(yelw, "X"), sg(grey1, " mark all finished"))))
			}
		}
		sub := "github · label mission · 3 live · 14 missions"
		if hide["comms"] {
			sub = "github · label mission · 2 live · 14 missions"
		}
		if show {
			sub += " · archived shown"
		}
		return mainPane(w, h, L(sg(purp, "▣ Projects › "), bd(fg1, "◆ Missions")), M(sub), body, nil, true)
	}
}

func p5archive(w, h int) []string {
	base := p5screen(w, h, "projects", false, false, nil, p5page(false, map[string]bool{"comms": true}, "comms", nil))
	rows := []Row{
		R(L(sg(purp, "◆ Missions"), sg(grey1, " · m/dotfiles/holotable-comms"))),
		R(L(sg(green, "✓ "), sg(fg0, "Mission succeeded 2d ago · GitHub #841 closed"))),
		Blank(),
		R(L(sg(grey1, "• "), sg(fg0, "Hidden from the sidebar and the project page"))),
		R(L(sg(grey1, "• "), sg(fg0, "History kept read-only, still searchable"))),
		R(L(sg(grey1, "• "), sg(fg0, "Crew sessions stop; their Rex tabs close"))),
		R(L(sg(grey1, "• "), sg(fg0, "The GitHub issue is left as it is"))),
		R(L(sg(grey1, "• "), bd(yelw, "."), sg(fg0, " shows archived; "), bd(yelw, "A"), sg(fg0, " on it restores it"))),
		Blank(),
		R(cat(button("y", "archive", orng), L(sp(1)), button("esc", "keep it", solid))),
	}
	return centered(base, modalBox(62, L(bd(orng, "Archive "), bd(fg1, "#holotable-comms"), bd(orng, "?")), rows, nil, orng), w, h)
}

func p5phone(show bool) func(w, h int) []string {
	return func(w, h int) []string {
		head := []Row{R(right(L(bd(fg1, "≡ holotable")), L(sg(grey1, "esc ")), w-4))}
		return sidebar(w, h, head, p5side("missions", w-4, show, nil), p5foot(show), true)
	}
}

func init() {
	hide := map[string]bool{"comms": true}
	protos["p5"] = []screen{
		{"list", func(w, h int) []string { return p5screen(w, h, "projects", false, false, nil, p5list(false)) }},
		{"page", func(w, h int) []string {
			return p5screen(w, h, "projects", false, false, nil, p5page(false, nil, "bus", nil))
		}},
		{"archive", p5archive},
		{"after", func(w, h int) []string {
			return p5screen(w, h, "projects", false, false, hide, p5page(false, nil, "bus", hide))
		}},
		{"shown-page", func(w, h int) []string {
			return p5screen(w, h, "projects", false, true, hide, p5page(true, nil, "a-holotable-comms", hide))
		}},
		{"shown-list", func(w, h int) []string { return p5screen(w, h, "a-vault-ledger", true, true, nil, p5list(true)) }},
	}
	protos["p5-phone"] = []screen{
		{"hidden", p5phone(false)},
		{"shown", p5phone(true)},
	}
}
