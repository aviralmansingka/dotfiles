package main

func p2side(cursor string) []Row {
	iw := sideW - 4
	mk := func(id string, l Line, r []Seg) Row {
		row := R(right(l, r, iw))
		if id == cursor {
			row.bg = bg5
		}
		return row
	}
	ch := func(id, name, proj string, r []Seg) Row {
		return mk(id, L(sg(grey1, "# "), sg(fg0, name), sg(grey0, " "+proj)), r)
	}
	return []Row{
		mk("inbox", L(sg(fg0, " @ Inbox")), unread("5")),
		mk("tasks", L(sg(fg0, " ◉ Tasks")), L(sg(grey1, "8 "))),
		mk("projects", L(sg(purp, " ▣ "), bd(fg1, "Projects")), L(sg(grey1, "5 "))),
		Blank(),
		mk("commander", L(sg(yelw, "★ "), sg(grey1, "# "), bd(fg1, "commander")), unread("1")),
		mk("general", L(sg(yelw, "★ "), sg(grey1, "# "), sg(fg0, "general")), nil),
		Blank(),
		mk("hdr", L(sg(grey1, "▾ Live")), L(sg(grey0, "by activity "))),
		ch("soc2-ev", "soc2-evidence", "SOC2", unread("2")),
		ch("bus", "bus-store", "Missions", unread("6")),
		ch("access", "access-review", "SOC2", L(sg(yelw, "◆ "))),
		ch("tracker", "tracker-sync", "Missions", L(sg(green, "● "))),
		ch("comms", "holotable-comms", "Missions", L(sg(green, "✓ "))),
		ch("billing", "billing-webhooks", "Mohzi", nil),
		ch("nix", "nix-profiles", "dotfiles", nil),
	}
}

type prow struct {
	id, indent, glyph, name, src string
	live, arch, missions, scope  string
}

var projRows = []prow{
	{"dotfiles", "", "◆", "dotfiles", "github  aviralmansingka/dotfiles", "1", "0", "—", "repo"},
	{"missions", "└ ", "◇", "Missions", "github  label mission", "3", "3", "2 open · 12 done", "scoped"},
	{"mohzi", "", "◆", "Mohzi", "linear  team MOH", "1", "0", "1 open", "repo"},
	{"soc2", "└ ", "◇", "SOC2", "linear  project “SOC2 Type I”", "2", "1", "2 open · 4 done", "scoped"},
	{"homelab", "", "◆", "homelab", "github  aviralmansingka/homelab", "0", "2", "0 open · 2 done", "repo"},
}

func col(s string, n int) string {
	r := []rune(s)
	if len(r) >= n {
		return string(r[:n])
	}
	return s + spaces(n-len(r))
}

func spaces(n int) string {
	b := make([]byte, max(n, 0))
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}

func p2table(cursor string, w int) []Row {
	rows := []Row{
		R(L(sg(grey1, "  "+col("PROJECT", 18)+col("SOURCE", 36)+col("LIVE", 6)+col("ARCHIVED", 10)+"MISSIONS"))),
		Sep(),
	}
	for _, p := range projRows {
		name := bd(fg1, p.name)
		if p.indent != "" {
			name = sg(fg0, p.name)
		}
		l := L(sg(grey0, "  "+p.indent), bd(purp, p.glyph+" "), name, sg("", spaces(18-len([]rune(p.indent))-2-len(p.name))),
			sg(grey1, col(p.src, 36)), bd(fg1, col(p.live, 6)), sg(grey0, col(p.arch, 10)), sg(fg0, p.missions))
		r := R(l)
		if p.id == cursor {
			r.bg = bg5
		}
		rows = append(rows, r)
	}
	rows = append(rows, Blank(), R(L(sg("", "  "), bd(yelw, "+ "), sg(grey1, "New project"))))
	return rows
}

func p2list(w, h int) []string {
	body := p2table("soc2", w)
	body = append(body, Blank(), Sep(), Blank(),
		R(L(bd(purp, "◇ SOC2"), sg(grey1, "  in Mohzi · Linear team MOH · project “SOC2 Type I”"))),
		Blank(),
		R(L(sg(grey1, col("LIVE", 52)), sg(grey1, "ARCHIVED"))),
		R(L(sg(grey1, "# "), bd(fg1, col("soc2-evidence", 20)), sg(green, "● "), sg(fg0, col("running S03/5", 28)), sg(grey0, "# vendor-inventory   ✓ 3 Dec"))),
		R(L(sg(grey1, "# "), sg(fg0, col("access-review", 20)), sg(yelw, "◆ "), sg(fg0, col("C01 waiting on you", 28)), sg(grey0, "  … 3 more · enter for all"))),
		Blank(),
		R(hint("enter", "open project", "+", "new", "e", "edit", "j/k", "move")),
	)
	return mainPane(w, h, L(bd(purp, "▣ "), bd(fg1, "Projects")), M("5 projects · 7 live channels · 6 archived · Linear and GitHub"), body, nil, true)
}

func p2detail(w, h int, marked map[string]bool, cursor string) []string {
	mk := func(id, name, status string, sc string, last string, done bool) Row {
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
		l := L(sg(bf, box), sg(grey1, "# "), bd(fg1, col(name, 22)), sg(sc, col(status, 30)), sg(grey0, last))
		r := R(l)
		if id == cursor {
			r.bg = bg5
		}
		return r
	}
	body := []Row{
		R(L(sg(grey1, "Source    "), sg(fg0, "Linear "), bd(fg1, "MOH"), sg(grey1, " › project "), bd(fg1, "SOC2 Type I"), sg(grey1, "   "), sg(blue, "linear.app/mohzi/project/soc2-type-i"))),
		R(L(sg(grey1, "Routes    "), sg(fg0, "a mission whose Linear issue is in project “SOC2 Type I”"))),
		R(L(sg(grey1, "Checkout  "), sg(fg0, "inherits Mohzi · homelab:/srv/mohzi"))),
		Blank(),
		R(L(bd(fg1, "▐ Live 4 ▌"), sg(grey1, "   Archived 1   Missions 6   Routing"))),
		Sep(),
		mk("ev", "soc2-evidence", "● running S03/5", green, "2 unread · 09:20", false),
		mk("access", "access-review", "◆ C01 waiting on you", yelw, "08:41", false),
		mk("pol", "soc2-policies", "✓ succeeded 1h ago", green, "MOH-214 done", true),
		mk("pen", "pentest-scope", "✕ canceled yesterday", grey1, "MOH-190 canceled", true),
		Blank(),
	}
	if marked != nil {
		body = append(body, R(L(sg(orng, "2 marked · "), bd(yelw, "A"), sg(grey1, " archive marked · "), bd(yelw, "space"), sg(grey1, " mark · "), bd(yelw, "X"), sg(grey1, " mark all finished"))))
	} else {
		body = append(body, R(L(sg(grey1, "2 finished missions still have live channels · "), bd(yelw, "X"), sg(grey1, " marks them"))))
	}
	return mainPane(w, h, L(sg(purp, "▣ Projects › Mohzi › "), bd(fg1, "◇ SOC2")), M("scoped project · 4 live · 1 archived · 6 missions"), body, nil, true)
}

func p2bulk(w, h int) []string {
	base := p2screen(w, h, "projects", func(w, h int) []string {
		return p2detail(w, h, map[string]bool{"pol": true, "pen": true}, "pen")
	})
	rows := []Row{
		R(L(sg(purp, "Mohzi › SOC2"))),
		Blank(),
		R(L(sg(grey1, "# "), bd(fg1, col("soc2-policies", 18)), sg(green, "✓ succeeded"), sg(grey0, " · 38 messages"))),
		R(L(sg(grey1, "# "), bd(fg1, col("pentest-scope", 18)), sg(grey1, "✕ canceled"), sg(grey0, "  · 12 messages"))),
		Blank(),
		R(L(sg(grey1, "• "), sg(fg0, "They move to the "), bd(fg1, "Archived"), sg(fg0, " tab; history is kept read-only"))),
		R(L(sg(grey1, "• "), sg(fg0, "Linear issues are left as they are"))),
		R(L(sg(grey1, "• "), bd(yelw, "A"), sg(fg0, " on the Archived tab restores one"))),
		Blank(),
		R(cat(button("y", "archive 2", orng), L(sp(1)), button("esc", "keep them", solid))),
	}
	return centered(base, modalBox(66, L(bd(orng, "Archive 2 channels?")), rows, nil, orng), w, h)
}

func p2new(w, h int) []string {
	opt := func(sel bool, name, desc string) Row {
		if sel {
			return Sel(L(bd(green, "● "), bd(fg1, col(name, 18)), sg(fg0, desc)))
		}
		return R(L(sg(grey1, "○ "), sg(fg0, col(name, 18)), sg(grey1, desc)))
	}
	body := []Row{
		R(L(sg(grey1, "1 Name  "), sg(grey0, "› "), bd(yelw, "2 Source"), sg(grey0, " › "), sg(grey1, "3 Routing"))),
		Blank(),
		R(L(bd(fg1, "Where do this project's missions live?"))),
		Blank(),
		opt(false, "GitHub repo", "every mission issue in a repo; a repo project"),
		opt(false, "GitHub label", "issues in a repo with a label, e.g. mission"),
		opt(false, "GitHub path", "missions whose steps touch a path, e.g. go/mission/"),
		opt(false, "GitHub project", "items on a Projects v2 board (needs GraphQL)"),
		opt(false, "Linear team", "every mission issue in a team; a repo project"),
		opt(true, "Linear project", "issues in one Linear project"),
		Blank(),
		R(L(sg(grey1, "  Linear projects in team "), bd(fg1, "MOH"), sg(grey1, ":"))),
		Sel(L(sg("", "  "), bd(fg1, col("SOC2 Type I", 22)), sg(grey1, "6 issues · 2 with a mission"))),
		R(L(sg("", "  "), sg(fg0, col("Pen test 2027", 22)), sg(grey1, "3 issues"))),
		R(L(sg("", "  "), sg(fg0, col("Onboarding v2", 22)), sg(grey1, "11 issues"))),
		Blank(),
		R(cat(button("enter", "next", green), L(sp(1)), button("shift-tab", "back", solid), L(sp(1)), button("esc", "cancel", solid))),
	}
	return p2screen(w, h, "projects", func(w, h int) []string {
		return mainPane(w, h, L(sg(purp, "▣ Projects › "), bd(fg1, "New project: SOC2"), sg(grey1, "  in Mohzi")), M("step 2 of 3 · saved to the bus project table, not to a file"), body, nil, true)
	})
}

func p2routing(w, h int) []string {
	body := []Row{
		R(L(bd(fg1, "How a new mission channel finds its project"), sg(grey1, " · first match wins, most specific first"))),
		Blank(),
		R(L(sg(grey1, col("#", 4)+col("PROJECT", 22)+col("MATCHES", 54)+"HITS"))),
		Sep(),
		R(L(sg(grey1, col("1", 4)), sg(purp, col("◇ SOC2", 22)), sg(fg0, col("linear issue in project “SOC2 Type I”", 54)), sg(grey1, "6"))),
		R(L(sg(grey1, col("2", 4)), sg(purp, col("◇ Missions", 22)), sg(fg0, col("github dotfiles issue with label mission", 54)), sg(grey1, "15"))),
		R(L(sg(grey1, col("3", 4)), sg(purp, col("◆ Mohzi", 22)), sg(fg0, col("linear issue in team MOH", 54)), sg(grey1, "1"))),
		R(L(sg(grey1, col("4", 4)), sg(purp, col("◆ dotfiles", 22)), sg(fg0, col("github issue in aviralmansingka/dotfiles", 54)), sg(grey1, "1"))),
		R(L(sg(grey1, col("5", 4)), sg(purp, col("◆ homelab", 22)), sg(fg0, col("github issue in aviralmansingka/homelab", 54)), sg(grey1, "2"))),
		R(L(sg(grey1, col("—", 4)), sg(orng, col("◌ Unfiled", 22)), sg(grey1, col("anything else, e.g. a vault mission or a new repo", 54)), sg(grey1, "0"))),
		Blank(),
		Sep(),
		R(L(bd(fg1, "Just landed"))),
		Blank(),
		Fill(L(bd(green, "+ "), bd(fg1, col("m/dotfiles/tracker-sync", 30)), sg(grey1, col("dotfiles#912 · labels mission, area:bus", 42)+"→ "), bd(purp, col("◇ Missions", 12)), sg(grey0, "rule 2")), bg3),
		R(L(sg(grey1, "  "), sg(fg0, col("m/mohzi/soc2-policies", 30)), sg(grey1, col("MOH-214 · project SOC2 Type I", 42)+"→ "), bd(purp, col("◇ SOC2", 12)), sg(grey0, "rule 1"))),
		R(L(sg(grey1, "  "), sg(fg0, col("m/mohzi/billing-webhooks", 30)), sg(grey1, col("MOH-171 · no project", 42)+"→ "), bd(purp, col("◆ Mohzi", 12)), sg(grey0, "rule 3"))),
		Blank(),
		R(hint("J/K", "reorder", ">", "move this channel", "t", "test a handle")),
	}
	return p2screen(w, h, "projects", func(w, h int) []string {
		return mainPane(w, h, L(sg(purp, "▣ Projects › "), bd(fg1, "Routing")), M("5 rules · new channels are filed when Cody creates the mission"), body, nil, true)
	})
}

func p2screen(w, h int, cursor string, main func(int, int) []string) []string {
	return hjoin(sidebar(sideW, h, meHead(), p2side(cursor), hint("P", "projects"), false), main(w-sideW, h))
}

func init() {
	protos["p2"] = []screen{
		{"list", func(w, h int) []string { return p2screen(w, h, "projects", p2list) }},
		{"detail", func(w, h int) []string {
			return p2screen(w, h, "projects", func(w, h int) []string { return p2detail(w, h, nil, "ev") })
		}},
		{"bulk-archive", p2bulk},
		{"new", p2new},
		{"routing", p2routing},
	}
}
