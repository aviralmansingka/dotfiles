package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
)

func headerLine(ms mission, n int) string {
	l := tMuted.Render(ms.Handle) + tFaint.Render("  ·  ") + trackerLink(ms) + tFaint.Render(" · synced "+ms.Synced)
	r := ""
	if ms.Captain != "" {
		r = tYelw.Render("▐CAP▌") + " " + tText.Render(ms.Captain)
	}
	return right(l, r, n)
}

func verifierDots(s step) string {
	var b strings.Builder
	for _, c := range s.Checks {
		b.WriteString(verdict(c.Verdict))
	}
	return b.String()
}

func stepRow(s step, n int, showChecks bool) string {
	title := stepMark(s.Status) + " " + tMuted.Render(s.ID) + " " + tBright.Render(s.Title)
	status := stepWord(s.Status)
	if s.Status == "running" {
		status += tFaint.Render(" " + itoa(s.Attempt) + "/" + itoa(s.Budget))
	}
	cols := fit(status, 13)
	if showChecks {
		cols += fit(verifierDots(s), 6)
	}
	cols += fit(tMuted.Render(s.Harness), 7) + fit(modelCell(s), 20)
	return fit(title, n-w(cols)-1) + " " + cols
}

func stepHead(n int, showChecks bool) string {
	cols := fit("status", 13)
	if showChecks {
		cols += fit("verif", 6)
	}
	cols += fit("runs on", 27)
	return tFaint.Render(fit("  step", n-w(cols)-1) + " " + cols)
}

func gateRow(g gate, n int) string {
	return "   " + fg(cLine).Render("┊ ") + tOrng.Render(g.ID) + " " + tText.Render(fit(g.Question, n-w(gateMark(g.Status))-12)) + " " + gateMark(g.Status)
}

func stepDetail(s step, n int) []string {
	var out []string
	ind := "     "
	out = append(out, ind+tFaint.Render("model   ")+tBright.Render(s.Harness+" · "+s.Model)+tFaint.Render("  configured"))
	if s.RunWith != "" {
		run := tYelw.Render(s.Harness+" · "+s.RunWith) + tFaint.Render("  running now")
		if s.Agent != "" {
			run += tFaint.Render(" · ") + tBlue.Render(s.Agent) + tFaint.Render(" · attempt "+itoa(s.Attempt)+"/"+itoa(s.Budget))
		}
		if s.RunWith != s.Model {
			run += tOrng.Render("  ↻ ") + tFaint.Render("attempt "+itoa(s.Attempt+1)+" uses the configured model")
		}
		out = append(out, ind+"        "+run)
	}
	if s.Acceptance != "" {
		for i, l := range wrap(s.Acceptance, n-18) {
			lead := tFaint.Render("accept  ")
			if i > 0 {
				lead = "        "
			}
			out = append(out, ind+lead+tText.Render(l))
		}
	}
	for _, c := range s.Checks {
		l := ind + verdict(c.Verdict) + " " + checkLabel(c)
		if c.Kind == "judge" {
			l += tFaint.Render("  " + c.Harness + " · " + c.Model)
		}
		out = append(out, l)
	}
	if s.Ticket != "" {
		out = append(out, ind+tFaint.Render("sub-issue ")+tLink.Render(s.Ticket))
	}
	return out
}

func stepsBlock(ms mission, n, cur int, focus, expand, showChecks bool) []string {
	out := []string{stepHead(n, showChecks)}
	for i, s := range ms.Steps {
		row := stepRow(s, n, showChecks)
		if i == cur && focus {
			row = sel(row, n, true)
		}
		out = append(out, row)
		if i == cur && expand {
			out = append(out, stepDetail(s, n)...)
		}
		for _, g := range ms.Gates {
			if g.After == s.ID {
				out = append(out, gateRow(g, n))
			}
		}
	}
	return out
}

func goalLines(ms mission, n int) []string {
	var out []string
	for i, l := range wrap(ms.Goal, n-7) {
		lead := tFaint.Render("goal   ")
		if i > 0 {
			lead = "       "
		}
		out = append(out, lead+tText.Render(l))
	}
	return out
}

func optRow(o modelOpt, cfg string, selected bool, n int) string {
	dot := "  "
	if o.Name == cfg {
		dot = tGreen.Render("● ")
	}
	row := dot + tBright.Render(fit(o.Name, 18)) + tMuted.Render(o.Note)
	if selected {
		return paint(fit(dot+tBright.Bold(true).Render(fit(o.Name, 18))+tText.Render(o.Note), n), cBg5)
	}
	return row
}

func harnessRow(cur int) string {
	h := ""
	for i, x := range harnesses {
		if i == cur {
			h += paint(tBright.Bold(true).Render(" "+x+" "), cBg5) + " "
		} else {
			h += tMuted.Render(" "+x+" ") + " "
		}
	}
	return h
}

func targetRows(m model, n int) []string {
	var out []string
	for i, t := range m.targets() {
		cur := tText.Render(t.Harness + " · " + t.Model)
		if t.Running != "" && t.Running != t.Model {
			cur = tYelw.Render(t.Running) + tFaint.Render(" now → ") + tBright.Render(t.Model)
		}
		if i == m.target {
			cur = tText.Render(harnesses[m.harnCur]+" · ") + tKey.Render(harnessModels[harnesses[m.harnCur]][m.modelCur].Name)
		}
		r := tBright.Render(fit(t.Name, 12)) + cur
		if i == m.target {
			r = sel(tKey.Render("▸ ")+r, n, true)
		} else {
			r = "  " + r
		}
		out = append(out, r)
	}
	return out
}

func writeNote(m model) string {
	s := m.sel().Steps[m.step]
	t := m.targets()[m.target]
	label := "model"
	if m.target > 0 {
		label = "judge." + strings.TrimPrefix(t.Name, "⚖ ") + ".model"
	}
	return tMuted.Render("writes ") + tText.Render(label+": "+harnessModels[harnesses[m.harnCur]][m.modelCur].Name) + tMuted.Render(" to ") + tLink.Render(s.Ticket)
}

func modelPopup(m model) []string {
	s := m.sel().Steps[m.step]
	in := 52
	l := []string{tFaint.Render(" runs on")}
	for _, r := range targetRows(m, in-1) {
		l = append(l, " "+r)
	}
	l = append(l, "", " "+tFaint.Render("harness ")+harnessRow(m.harnCur), "")
	for i, o := range harnessModels[harnesses[m.harnCur]] {
		l = append(l, " "+optRow(o, m.targets()[m.target].Model, i == m.modelCur, in-2))
	}
	l = append(l, "")
	if s.RunWith != "" && m.target == 0 {
		l = append(l, " "+tYelw.Render("◉ ")+tMuted.Render(s.Agent+" keeps "+s.RunWith+" for attempt "+itoa(s.Attempt)))
		l = append(l, "   "+tMuted.Render("attempt "+itoa(s.Attempt+1)+" starts on the new model"))
	}
	if m.target > 0 {
		l = append(l, " "+tPurp.Render("⚖ ")+tMuted.Render("the judge's next verdict uses it"))
	}
	l = append(l, " "+writeNote(m))
	l = append(l, "", " "+keys("tab", "trooper/judge", "h/l", "harness", "j/k", "model", "↵", "save"))
	return frame(in+2, len(l)+2, tBold.Render(s.ID+" models"), true, l, "")
}

func diffLine(s string, n int) string {
	switch {
	case strings.HasPrefix(s, "+"):
		return paint(fit(tGreen.Render(s), n), cAddBg)
	case strings.HasPrefix(s, "-"):
		return paint(fit(tRed.Render(s), n), cDelBg)
	}
	return tMuted.Render(s)
}

func diffOf(hs []hunk, n int) []string {
	var out []string
	for _, h := range hs {
		out = append(out, tFaint.Render("@@ ")+tBright.Render(h.Where))
		for _, l := range h.Lines {
			if w(l) > n {
				for i, part := range wrap(l[2:], n-2) {
					p := l[:2]
					if i > 0 {
						p = l[:1] + " "
					}
					out = append(out, diffLine(p+part, n))
				}
				continue
			}
			out = append(out, diffLine(l, n))
		}
	}
	return out
}

func who(kind string) string {
	if kind == "cody" {
		return tOrng.Render("▐CMD▌") + " " + tBright.Render("cody")
	}
	return tGreen.Render("▐AVI▌") + " " + tBright.Render("aviral")
}

func say(kind, when, text string, n int) []string {
	out := []string{who(kind) + tFaint.Render("  "+when)}
	for _, l := range wrap(text, n-2) {
		out = append(out, "  "+tText.Render(l))
	}
	return out
}

func decision(when, verdictLine, note string, n int) []string {
	out := []string{who("me") + "  " + tYelw.Render("◆ decision") + tFaint.Render("  "+when)}
	out = append(out, "  "+verdictLine)
	if note != "" {
		for _, l := range wrap(note, n-6) {
			out = append(out, "  "+fg(cLine).Render("┃ ")+tText.Italic(true).Render(l))
		}
	}
	return out
}

func editCard(id, title string, hs []hunk, state string, open bool, n int) []string {
	changes := 0
	for _, h := range hs {
		for _, l := range h.Lines {
			if strings.HasPrefix(l, "+") || strings.HasPrefix(l, "-") {
				changes++
			}
		}
	}
	tag := tYelw.Render("● pending")
	switch state {
	case "accepted":
		tag = tGreen.Render("✓ accepted")
	case "rejected":
		tag = tRed.Render("✗ rejected")
	}
	head := tBold.Render("edit "+id) + tFaint.Render(" · ") + tText.Render(title)
	out := []string{"  " + right(head, tag, n-2)}
	if open {
		for _, l := range diffOf(hs, n-4) {
			out = append(out, "    "+l)
		}
	} else if hs == nil {
		out = append(out, "    "+tFaint.Render("▸ diff folded"))
	} else {
		out = append(out, "    "+tFaint.Render("▸ "+itoa(len(hs))+" hunks · "+itoa(changes)+" changed lines"))
	}
	return out
}

type tevent struct{ kind string }

func (m model) history() []string {
	var ev []string
	if m.e8 >= 1 {
		ev = append(ev, "ask8", "v1")
	}
	if m.e8 >= 2 {
		ev = append(ev, "rej", "v2")
	}
	if m.e7 == 1 {
		ev = append(ev, "acc7")
	}
	if m.e8 == 3 {
		ev = append(ev, "acc8")
	}
	return ev
}

func threadLines(m model, ms mission, n int, inline bool) []string {
	if ms.Handle != "dotfiles/tracker-sync" {
		return []string{tFaint.Render("no edits yet")}
	}
	rev := 14
	var out []string
	add := func(ls []string) { out = append(out, ls...); out = append(out, "") }
	add(say("me", "yesterday", "S05 should drive a real issue, not just run unit tests.", n))
	add(say("cody", "yesterday", "Swapped S05's check for a drive tape.", n))
	out = out[:len(out)-1]
	add(editCard("#6", "S05 checks", nil, "accepted", false, n))
	add(decision("yesterday", tGreen.Render("✓ accepted edit #6")+tMuted.Render(" · spec rev 13 → 14"), "", n))
	add(say("me", "12:06", "Run S05 on pi with haiku, it's only a tape.", n))
	e7state := "pending"
	if m.e7 == 1 {
		e7state = "accepted"
	}
	add(say("cody", "12:06", "One change to S05's labels.", n))
	out = out[:len(out)-1]
	add(editCard("#7", "S05 on pi · claude-haiku-5-5", hunks7, e7state, inline && m.edit == 7 && m.e7 == 0, n))
	for _, e := range m.history() {
		switch e {
		case "ask8":
			add(say("me", "12:14", askText, n))
		case "v1":
			st := "pending"
			if m.e8 >= 2 {
				st = "rejected"
			}
			add(say("cody", "12:14", "Attempts 1 and 2 both fail TestConflict: neither agrees on what \"reverted\" means. Edit #8 pins the case, tightens acceptance and stops you before S04.", n))
			out = out[:len(out)-1]
			add(editCard("#8 v1", "S03 conflict case", hunks8v1, st, inline && m.edit == 8 && m.e8 == 1, n))
		case "rej":
			add(decision("12:16", tRed.Render("✗ rejected edit #8 v1"), m.feedbackText(), n))
		case "v2":
			st := "pending"
			if m.e8 == 3 {
				st = "accepted"
			}
			add(say("cody", "12:16", "Revised: attempts stay at 3, and C03 moves after S04 so you also see the revert comment.", n))
			out = out[:len(out)-1]
			add(editCard("#8 v2", "S03 conflict case", hunks8v2, st, inline && m.edit == 8 && m.e8 == 2, n))
		case "acc7":
			rev++
			add(decision("12:18", tGreen.Render("✓ accepted edit #7")+tMuted.Render(" · spec rev "+itoa(rev-1)+" → "+itoa(rev)+" · wrote #917"), "", n))
		case "acc8":
			rev++
			add(decision("12:18", tGreen.Render("✓ accepted edit #8 v2")+tMuted.Render(" · spec rev "+itoa(rev-1)+" → "+itoa(rev)+" · wrote #915, created #931"), "", n))
		}
	}
	return out
}

func (m model) feedbackText() string {
	if m.feedback != "" {
		return m.feedback
	}
	return feedbackText
}

func pendingBar(m model, n int) []string {
	var items []string
	if m.e7 == 0 {
		it := tText.Render("#7 S05 on pi")
		if m.edit == 7 {
			it = tKey.Render("▸ ") + tBright.Bold(true).Render("#7 S05 on pi")
		}
		items = append(items, it)
	}
	if m.e8 == 1 || m.e8 == 2 {
		v := "v1"
		if m.e8 == 2 {
			v = "v2"
		}
		it := tText.Render("#8 " + v + " S03 conflict")
		if m.edit == 8 {
			it = tKey.Render("▸ ") + tBright.Bold(true).Render("#8 "+v+" S03 conflict")
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return []string{tGreen.Render("✓ ") + tMuted.Render("no pending edits · spec rev "+itoa(14+m.e7+boolInt(m.e8 == 3)))}
	}
	return []string{
		tYelw.Render(itoa(len(items))+" pending ") + strings.Join(items, tFaint.Render("  ·  ")),
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func threadKeys(m model) string {
	switch m.mode {
	case compose:
		return keys("↵", "send to cody", "esc", "cancel")
	case feedback:
		return keys("↵", "reject with feedback", "esc", "cancel")
	}
	return keys("A", "accept", "R", "reject with feedback", "j/k", "edit", "E", "ask cody", "esc", "back")
}

func composer(m model, n int, hint string) []string {
	text := m.draft
	cursor := lg.NewStyle().Background(lg.Color(cYelw)).Render(" ")
	lead := tKey.Render(" › ")
	if m.mode == feedback {
		lead = tRed.Render(" ✗ ")
	}
	if text == "" {
		if m.mode != compose && m.mode != feedback {
			cursor = ""
		}
		return []string{paint(fit(lead+cursor+tFaint.Render(" "+hint), n), cSolid)}
	}
	lines := wrap(text, n-6)
	var out []string
	for i, l := range lines {
		ld := "   "
		if i == 0 {
			ld = lead
		}
		l = tBright.Render(l)
		if i == len(lines)-1 {
			l += cursor
		}
		out = append(out, paint(fit(ld+l, n), cSolid))
	}
	return out
}

func composerHint(m model) string {
	if m.mode == feedback {
		return "why reject edit #8? cody revises and re-asks…"
	}
	return "ask cody to change this mission…"
}

func threadPane(m model, ms mission, n, h int, inline bool) []string {
	body := threadLines(m, ms, n, inline)
	bottom := []string{rule(n)}
	bottom = append(bottom, pendingBar(m, n)...)
	bottom = append(bottom, composer(m, n, composerHint(m))...)
	room := h - len(bottom)
	if len(body) > room {
		body = body[len(body)-room:]
	}
	return append(pad(body, room, n), bottom...)
}

func threadTitle(ms mission) string {
	return tBold.Render("m/"+strings.Split(ms.Handle, "/")[1]) + tFaint.Render(" › ") + tBright.Render("edits") + tFaint.Render(" · with ") + tOrng.Render("cody")
}

var activity = []string{
	"12:04  trooper-4  S03 attempt 2 started on claude-sonnet-5-5",
	"12:03  you        S03 model → claude-opus-5-5 (from attempt 3)",
	"11:58  check      S03 go test ./internal/app/trackersync/... failed: TestConflict",
	"11:20  you        accepted C01 · \"granular enough\"",
}

func activityBlock(n int) []string {
	out := []string{tFaint.Render("recent")}
	for _, a := range activity {
		out = append(out, tMuted.Render(fit(a[:7], 7))+tBlue.Render(fit(strings.TrimSpace(a[7:17]), 11))+tText.Render(fit(a[18:], n-18)))
	}
	return out
}
