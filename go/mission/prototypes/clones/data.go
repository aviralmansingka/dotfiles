package main

import (
	"sort"
	"time"
)

type kind int

const (
	kProject kind = iota
	kMission
	kStep
	kAttempt
)

type quality int

const (
	qExact quality = iota
	qComputed
	qEstimated
	qMissing
)

type rate struct{ in, out, cr, cw float64 }

var placeholderRates = map[string]rate{
	"opus":        {5, 25, 0.5, 6.25},
	"sonnet":      {3, 15, 0.3, 3.75},
	"gpt-6.1-sol": {2, 10, 0.1, 2.5},
	"kimi-fast":   {6, 30, 0.6, 0},
}

type node struct {
	kind            kind
	id, title       string
	agent, harness  string
	model, where    string
	state           string
	in, out, cr, cw int64
	cost            float64
	dur             time.Duration
	burn            float64
	q               quality
	cwMissing       bool
	ago             int
	session, seat   string
	turns           []turn
	kids            []*node
	open            bool
	parent          *node
	spark           []float64
	activity        string
	startMin, ctx   int
	phase           string
}

type turn struct {
	at      string
	in, out int64
	cr      int64
	cost    float64
	dur     time.Duration
	note    string
	q       quality
}

func att(agent, harness, model, where, state string, in, out, cr, cw int64, dur time.Duration, ago int, q quality) *node {
	n := &node{kind: kAttempt, agent: agent, harness: harness, model: model, where: where, state: state,
		in: in, out: out, cr: cr, cw: cw, dur: dur, ago: ago, q: q}
	r := placeholderRates[model]
	n.cost = float64(in)/1e6*r.in + float64(out)/1e6*r.out + float64(cr)/1e6*r.cr + float64(cw)/1e6*r.cw
	if harness == "codex" {
		n.cwMissing = true
	}
	if state == "running" && dur > 0 {
		n.burn = n.cost / dur.Hours()
	}
	return n
}

func grp(k kind, id, title, state string, kids ...*node) *node {
	n := &node{kind: k, id: id, title: title, state: state, kids: kids}
	for _, c := range kids {
		c.parent = n
	}
	return n
}

func m(min int) time.Duration { return time.Duration(min) * time.Minute }

func sampleTree() []*node {
	s01 := att("captain", "claude", "opus", "lab · rex", "done", 412_000, 61_000, 3_880_000, 290_000, m(38), 0, qComputed)
	s01.session, s01.seat = "c41e9a07", "rex · dotfiles · tab captain"
	s02 := att("trooper-1", "pi", "gpt-6.1-sol", "lab · rex", "running", 1_240_000, 148_000, 9_310_000, 0, m(52), 0, qExact)
	s02.session, s02.seat = "2025-12-21T09-14_7f3c", "rex · dotfiles · tab wt-M112-S02"
	s02.spark = []float64{1, 2, 2, 3, 5, 4, 6, 7, 5, 8, 9, 7}
	s02.activity = "editing prototypes/clones/ledger.go"
	s02t := att("trooper-2", "claude", "sonnet", "lab · rex", "running", 220_000, 31_000, 1_920_000, 140_000, m(17), 0, qComputed)
	s02t.session, s02t.seat = "9b02d6e1", "rex · dotfiles · tab wt-M112-S02b"
	s02t.spark = []float64{3, 4, 2, 2, 3, 5, 6, 4, 3, 3, 2, 4}
	s02t.activity = "running go test ./prototypes/..."
	s03 := att("judge", "codex", "gpt-6.1-sol", "lab · dispatch", "queued", 0, 0, 0, 0, 0, 0, qComputed)

	m112 := grp(kMission, "M-112", "Clones telemetry", "running",
		grp(kStep, "S01", "data audit", "done", s01),
		grp(kStep, "S02", "three prototypes", "running", s02, s02t),
		grp(kStep, "S03", "verify", "queued", s03))

	a1 := att("trooper-1", "claude", "opus", "lab · rex", "failed", 980_000, 74_000, 6_100_000, 510_000, m(71), 2, qComputed)
	a1.session, a1.seat = "e7d1c3aa", "ended · worktree wt-M109-S01 kept"
	a2 := att("trooper-1", "claude", "opus", "lab · rex", "done", 610_000, 58_000, 4_420_000, 330_000, m(44), 2, qComputed)
	a2.session, a2.seat = "51ab0f92", "ended · worktree wt-M109-S01 kept"
	b1 := att("trooper-2", "pi", "gpt-6.1-sol", "lab · rex", "done", 880_000, 97_000, 7_050_000, 0, m(63), 3, qExact)
	b1.session = "2025-12-18T15-02_a91e"
	c1 := att("judge", "codex", "gpt-6.1-sol", "lab · dispatch", "done", 1_610_000, 22_000, 1_180_000, 0, m(9), 3, qComputed)
	c1.session = "rollout-0193f2"
	m109 := grp(kMission, "M-109", "Rex worktree tabs", "done",
		grp(kStep, "S01", "rex tab api", "done", a1, a2),
		grp(kStep, "S02", "O opens agent", "done", b1),
		grp(kStep, "S03", "judge", "done", c1))

	u1 := att("captain", "claude", "sonnet", "lab · dispatch", "done", 96_000, 8_000, 610_000, 44_000, m(3), 0, qComputed)
	u1.session, u1.title = "77c0e2b4", "#general · 6 turns"
	u2 := att("commander", "pi", "kimi-fast", "lab · dispatch", "done", 140_000, 12_000, 820_000, 0, m(5), 1, qExact)
	u2.session, u2.title = "2025-12-20T21-40_c0d2", "#ops · 3 turns"
	unf := grp(kMission, "—", "outside a mission", "done",
		grp(kStep, "", "dispatch turns", "done", u1, u2))

	dot := grp(kProject, "dotfiles", "Missions", "running", m112, m109, unf)

	x1 := att("Cody", "claude", "opus", "modal", "done", 530_000, 66_000, 4_900_000, 380_000, m(41), 0, qComputed)
	x1.session, x1.seat = "d0f3b9c2", "ended · state blob 3f2a91"
	x2 := att("Cody", "claude", "opus", "modal", "running", 300_000, 29_000, 2_400_000, 190_000, m(22), 0, qEstimated)
	x2.session, x2.seat = "aa14e760", "sandbox sb-81c2"
	x2.spark = []float64{2, 3, 5, 6, 6, 7, 8, 8, 9, 9, 8, 9}
	x2.activity = "turn 4 · waiting on sandbox"
	x3 := att("trooper-1", "pi", "kimi-fast", "lab · rex", "failed", 760_000, 41_000, 3_100_000, 0, m(29), 1, qExact)
	x3.session = "2025-12-20T11-05_e4b1"
	m31 := grp(kMission, "M-31", "Evidence collector", "running",
		grp(kStep, "S01", "control map", "done", x1),
		grp(kStep, "S02", "collectors", "running", x2),
		grp(kStep, "S03", "policy drafts", "failed", x3))
	y1 := att("Cody", "claude", "sonnet", "modal", "done", 1_900_000, 120_000, 12_600_000, 800_000, m(96), 5, qComputed)
	y1.session = "0c9d1e55"
	y2 := att("judge", "codex", "gpt-6.1-sol", "lab · dispatch", "done", 1_200_000, 18_000, 900_000, 0, m(7), 5, qComputed)
	y2.session = "rollout-01a7c4"
	m28 := grp(kMission, "M-28", "Vendor review", "done",
		grp(kStep, "S01", "questionnaires", "done", y1),
		grp(kStep, "S02", "judge", "done", y2))
	moh := grp(kProject, "Mohzi", "SOC2", "running", m31, m28)

	roots := []*node{dot, moh}
	enrich(roots)
	for _, r := range roots {
		setParents(r)
	}
	s02.turns = []turn{
		{"09:14", 180_000, 21_000, 0, 0, m(6), "read brief, AGENTS.md", qExact},
		{"09:20", 210_000, 18_000, 1_400_000, 0, m(9), "audit usage.py, harness.go", qExact},
		{"09:29", 260_000, 33_000, 2_100_000, 0, m(12), "scaffold prototype", qExact},
		{"09:41", 330_000, 41_000, 2_700_000, 0, m(14), "ledger view + drive tape", qExact},
		{"09:55", 260_000, 35_000, 3_110_000, 0, m(11), "running · roster view", qExact},
	}
	for i := range s02.turns {
		t := &s02.turns[i]
		r := placeholderRates["gpt-6.1-sol"]
		t.cost = float64(t.in)/1e6*r.in + float64(t.out)/1e6*r.out + float64(t.cr)/1e6*r.cr
	}
	return roots
}

func setParents(n *node) {
	for _, c := range n.kids {
		c.parent = n
		setParents(c)
	}
}

type totals struct {
	in, out, cr, cw int64
	cost            float64
	dur             time.Duration
	running, n      int
	burn            float64
	q               quality
	cwMissing       bool
}

func (n *node) sum(window int) totals {
	if n.kind == kAttempt {
		if !inWindow(n.ago, window) {
			return totals{}
		}
		t := totals{in: n.in, out: n.out, cr: n.cr, cw: n.cw, cost: n.cost, dur: n.dur, n: 1, burn: n.burn, q: n.q, cwMissing: n.cwMissing}
		if n.state == "running" {
			t.running = 1
		}
		return t
	}
	var t totals
	for _, c := range n.kids {
		s := c.sum(window)
		t.in += s.in
		t.out += s.out
		t.cr += s.cr
		t.cw += s.cw
		t.cost += s.cost
		t.dur += s.dur
		t.running += s.running
		t.n += s.n
		t.burn += s.burn
		t.cwMissing = t.cwMissing || s.cwMissing
		if s.n > 0 && s.q > t.q {
			t.q = s.q
		}
	}
	return t
}

func inWindow(ago, window int) bool {
	switch window {
	case 0:
		return ago == 0
	case 1:
		return ago < 7
	}
	return true
}

var windows = []string{"Today", "7 days", "All"}
var sorts = []string{"tree", "$", "time"}

func sortKids(kids []*node, by, window int) []*node {
	out := append([]*node(nil), kids...)
	if by == 0 {
		return out
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].sum(window), out[j].sum(window)
		if by == 1 {
			return a.cost > b.cost
		}
		return a.dur > b.dur
	})
	return out
}

func (n *node) path() string {
	var parts []string
	for p := n; p != nil; p = p.parent {
		switch p.kind {
		case kProject:
			parts = append([]string{p.id + " › " + p.title}, parts...)
		case kMission, kStep:
			if p.id != "" {
				parts = append([]string{p.id}, parts...)
			}
		}
	}
	out := ""
	for i, s := range parts {
		if i > 0 {
			out += " › "
		}
		out += s
	}
	return out
}

func (n *node) label() string {
	switch n.kind {
	case kProject:
		return n.id + " › " + n.title
	case kMission, kStep:
		if n.id == "" {
			return n.title
		}
		return n.id + "  " + n.title
	}
	if n.title != "" {
		return n.agent + " · " + n.title
	}
	return n.agent
}

func (n *node) step() *node {
	if n.kind == kAttempt {
		return n.parent
	}
	return n
}

func running(roots []*node) []*node {
	var out []*node
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt && n.state == "running" {
			out = append(out, n)
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
}

func finished(roots []*node, window int) []*node {
	var out []*node
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt && n.state != "running" && n.state != "queued" && inWindow(n.ago, window) {
			out = append(out, n)
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
}

func timeMin(v float64) time.Duration { return time.Duration(v * float64(time.Minute)) }
