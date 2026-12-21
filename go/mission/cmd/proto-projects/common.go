package main

import "strings"

const sideW = 34

func meHead() []Row {
	return []Row{R(L(bd(fg1, "holotable"))), R(cat(role("AVI", green), L(sg(fg0, " aviral"))))}
}

func soc2Messages(w int, selectedCheckpoint bool) []Row {
	rows := []Row{daySep("Today", w-2)}
	rows = append(rows, messages([]Msg{
		{badge: role("CAP", yelw), name: "captain-soc2-evidence", via: "Mohzi › SOC2", at: "09:12",
			body: []Line{T("S02 passed: 41 of 44 controls have evidence linked in Vanta. Three need a human."),
				L(sg(fg0, "Linear "), sg(blue, "MOH-198"), sg(fg0, " updated; sub-issues "), sg(blue, "MOH-199…MOH-203"), sg(fg0, "."))}},
		{badge: role("CAP", yelw), name: "captain-soc2-evidence", at: "09:14", selected: selectedCheckpoint,
			body: []Line{
				L(bd(yelw, "◆ C01 "), bd(fg1, "Is the evidence index ready for the auditor?")),
				M("after S02 · the index is at evidence/index.md · 3 controls flagged"),
				cat(button("A", "approve", green), L(sg("", " ")), button("V", "ask for changes", orng)),
			}},
		{badge: role("T01", aqua), name: "trooper-soc2-evidence-1", at: "09:20",
			body: []Line{T("Starting S03: draft the access-review memo from the Okta export.")}},
	}, w-2)...)
	return rows
}

func soc2Main(w, h int, sel bool) []string {
	return mainPane(w, h,
		L(bd(fg1, "# soc2-evidence")),
		L(sg(grey1, "Mohzi › SOC2 · "), sg(blue, "Linear MOH-198"), sg(grey1, " · m/mohzi/soc2-evidence · running S03/5")),
		soc2Messages(w, sel), L(sg(grey1, "Message #soc2-evidence")), false)
}

func commsMain(w, h int) []string {
	rows := []Row{daySep("Mon 14 Dec", w-2)}
	rows = append(rows, messages([]Msg{
		{badge: role("CAP", yelw), name: "captain-holotable-comms", via: "dotfiles › Missions", at: "16:02",
			body: []Line{T("All five steps passed. PR #849 merged by Mergify."), L(sg(fg0, "GitHub "), sg(blue, "dotfiles#841"), sg(fg0, " closed as completed."))}},
		{badge: role("AVI", green), name: "aviral", at: "16:10", body: []Line{T("Nice. Archiving this one.")}},
	}, w-2)...)
	return mainPane(w, h, L(bd(fg1, "# holotable-comms")),
		L(sg(grey1, "dotfiles › Missions · "), sg(blue, "GitHub #841"), sg(grey1, " · "), sg(green, "✓ succeeded"), sg(grey1, " 2d ago")),
		rows, L(sg(grey1, "Message #holotable-comms")), false)
}

func modalBox(w int, title Line, rows []Row, footer Line, border string) []string {
	all := append([]Row{R(title), Sep()}, rows...)
	return box(w, len(all)+2, border, all, footer)
}

func hint(pairs ...string) Line {
	var l Line
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			l = append(l, sg(grey0, " · "))
		}
		l = append(l, bd(yelw, pairs[i]), sg(grey1, " "+pairs[i+1]))
	}
	return l
}

func sp(n int) Seg { return sg("", strings.Repeat(" ", n)) }

func toast(w int, l Line) []string {
	return box(w, 3, green, []Row{R(l)}, nil)
}
