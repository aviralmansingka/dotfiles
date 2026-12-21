package main

import "strings"

func missionMark(s string) string {
	switch s {
	case "running":
		return tYelw.Render("◉") + tBright.Render(" running")
	case "ready":
		return tGreen.Render("○") + tBright.Render(" ready")
	case "checkpoint":
		return tOrng.Render("◆") + tBright.Render(" your call")
	case "done":
		return tMuted.Render("✓ done")
	case "failed":
		return tRed.Render("✗ failed")
	}
	return tFaint.Render("◌ " + s)
}

func missionIcon(s string) string {
	return strings.SplitN(missionMark(s), " ", 2)[0]
}

func stepMark(s string) string {
	switch s {
	case "passed":
		return tMuted.Render("✓")
	case "running":
		return tYelw.Render("◉")
	case "ready":
		return tGreen.Render("○")
	case "needs_changes":
		return tOrng.Render("↺")
	case "failed":
		return tRed.Render("✗")
	}
	return tFaint.Render("◌")
}

func stepWord(s string) string {
	switch s {
	case "passed":
		return tMuted.Render("passed")
	case "running":
		return tYelw.Render("running")
	case "ready":
		return tGreen.Render("ready")
	case "needs_changes":
		return tOrng.Render("changes")
	}
	return tFaint.Render(s)
}

func verdict(v string) string {
	switch v {
	case "pass":
		return tGreen.Render("✓")
	case "fail":
		return tRed.Render("✗")
	case "running":
		return tYelw.Render("◉")
	case "pending":
		return tYelw.Render("…")
	}
	return tFaint.Render("·")
}

func gateMark(s string) string {
	switch s {
	case "accepted":
		return tMuted.Render("◇ accepted")
	case "pending":
		return tOrng.Render("◆ waiting on you")
	case "changes_requested":
		return tOrng.Render("◆ changes asked")
	}
	return tFaint.Render("◇ not reached")
}

func trackerLink(m mission) string {
	return tBlue.Render("↗ ") + tLink.Render(m.Ticket)
}

func trackerName(t string) string {
	if t == "linear" {
		return "Linear"
	}
	return "GitHub"
}

func modelCell(s step) string {
	h := tMuted.Render(fit(s.Harness, 7))
	if s.RunWith == "" {
		return h + tText.Render(s.Model)
	}
	if s.RunWith != s.Model {
		return h + tYelw.Render(s.RunWith) + tFaint.Render(" → ") + tBright.Render(s.Model)
	}
	return h + tYelw.Render(s.RunWith)
}

func bar(done, total, n int) string {
	if total == 0 {
		return ""
	}
	f := done * n / total
	return tGreen.Render(strings.Repeat("▰", f)) + tFaint.Render(strings.Repeat("▱", n-f))
}

func checkLabel(c check) string {
	if c.Kind == "judge" {
		return tPurp.Render("⚖ ") + tText.Render(c.Name)
	}
	return tFaint.Render("$ ") + tText.Render(c.Name)
}
