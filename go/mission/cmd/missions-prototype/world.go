package main

import (
	"fmt"
	"math/rand"
	"slices"
)

type state int

const (
	waiting state = iota
	working
	checking
	call
	done
)

type gate struct {
	q    string
	opts [][2]string // empty: a checkpoint to approve
	pick int
}

type step struct {
	id, title string
	m         *mission
	needs     []*step
	st        state
	prog      float64
	speed     float64
	attempt   int
	flop      bool // the verifiers send the first attempt back
	votes     string
	voteAt    int
	add, del  int
	by        *agent
	gate      *gate
	hold      int // an approval can be undone until then
	moved     int
	depth     int
	track     int
	turns     []*turn
}

type say struct {
	who, text string
	at        string
	born      int
}

type mission struct {
	id, title, project, goal, pr string
	num                          int
	col                          rgb
	steps                        []*step
	log                          []say
	paused, merged               bool
	moved                        int
	hist                         []slice
}

type slice struct {
	st   byte // ' ' nothing, w working, x sent back, c your call, d passed, p paused
	n    int
	text string
}

type agent struct {
	name, harness string
	shape         int
	col           rgb
	step          *step
	freed         int
}

type turn struct {
	s    *step
	who  string
	kind byte // w working, d kept, x sent back
	at   string
}

const sliceTicks = 60 // three seconds stand for ten minutes

type world struct {
	now      int
	still    bool
	r        *rand.Rand
	ms       []*mission
	crew     []*agent
	turns    []*turn
	queue    int
	num      int
	prs      int
	merged   int
	mergedAt []float64
	spend    []float64
	busy     []float64
	flow     [][2]float64 // cards moved by agents, by you
	undo     func()
	toast    string
	toastTo  int
}

func (s *step) ready(now int) bool {
	for _, n := range s.needs {
		if n.st != done || n.hold > now {
			return false
		}
	}
	return s.st == waiting && !s.m.paused
}

type spec struct {
	title, project, goal string
	steps                []sspec
}
type sspec struct {
	title string
	needs string // digits of earlier steps
	flop  bool
	gate  *gate
}

func ok(q string) *gate { return &gate{q: q, pick: -1} }
func pick(q string, o ...[2]string) *gate {
	return &gate{q: q, opts: o, pick: -1}
}

func specs() []spec {
	return []spec{
		{"Judges vote on step output", "dotfiles", "Three judges read each step before it counts as done.", []sspec{
			{"Give judges the diff", "", false, nil}, {"Count the votes", "1", false, pick("The judges split 1 to 1. Who decides?", [2]string{"Ask me", "A split waits for your answer"}, [2]string{"The captain decides", "Faster, and you see it afterwards"}, [2]string{"Add a third judge", "Costs one more turn each time"})}, {"Show votes on the card", "2", false, nil}}},
		{"Tracker edits reach the bus", "dotfiles", "An edit to the GitHub issue changes the running mission.", []sspec{
			{"Read edits from GitHub", "", false, nil}, {"Refuse unsafe edits", "1", false, nil}, {"Undo refused edits", "2", true, nil}, {"Explain each refusal", "2", false, nil}, {"Record a tape", "34", false, ok("The tape shows an edit landing in 2 seconds. Ship it?")}}},
		{"One Rex session per worktree", "dotfiles", "Every agent of a mission opens in the same place.", []sspec{
			{"Name sessions by worktree", "", false, nil}, {"Open tabs on start", "1", false, nil}, {"Close tabs on finish", "1", false, nil}, {"Survive a Rex restart", "23", false, nil}}},
		{"Clean up orphan notes", "vault", "No note is left with nothing pointing at it.", []sspec{
			{"Fix broken links", "", false, nil}, {"Archive 14 notes", "1", false, ok("14 notes move to the archive. All can be brought back. Go ahead?")}, {"Rebuild the index", "2", false, nil}}},
		{"Services return after reboot", "homelab", "The lab is fully back two minutes after power returns.", []sspec{
			{"List every service", "", false, nil}, {"Wait for the bus", "1", true, nil}, {"Reboot and measure", "2", false, ok("This reboots the lab for about 2 minutes. Ready?")}}},
		{"Write the week 52 log", "vault", "One page on what shipped this week.", []sspec{
			{"Collect merged work", "", false, nil}, {"Collect decisions", "", false, nil}, {"Write the page", "12", false, nil}}},
		{"Search finds old threads", "dotfiles", "Search covers finished channels too.", []sspec{
			{"Index finished channels", "", false, nil}, {"Rank by last reply", "1", true, nil}, {"Show the channel name", "1", false, nil}, {"Record a tape", "23", false, ok("Search finds a thread from October in 40 ms. Ship it?")}}},
		{"Restore backups every night", "homelab", "A backup counts only once it has been restored.", []sspec{
			{"Copy to storage", "", false, nil}, {"Restore on the dev box", "1", false, nil}, {"Report a bad restore", "2", false, nil}}},
		{"Snooze from the phone", "dotfiles", "Snoozing takes one tap.", []sspec{
			{"Add a snooze sheet", "", false, nil}, {"Pick a time by tapping", "1", false, ok("The sheet offers 1 hour, tonight and tomorrow. Good?")}, {"Wake on time", "1", false, nil}}},
		{"Runbooks open from alerts", "vault", "Each alert links to the page that fixes it.", []sspec{
			{"Match alerts to pages", "", false, nil}, {"Write missing pages", "1", true, nil}, {"Add the links", "2", false, nil}}},
		{"Usage per mission", "dotfiles", "Every mission shows what it cost.", []sspec{
			{"Add up turns", "", false, nil}, {"Show cost on cards", "1", false, pick("Show cost in dollars or tokens?", [2]string{"Dollars", "Easy to compare"}, [2]string{"Tokens", "Same number on every plan"})}, {"Warn over budget", "1", false, nil}}},
		{"Dev box sleeps when idle", "homelab", "No agent working means no machine running.", []sspec{
			{"Spot an idle hour", "", false, nil}, {"Shut down cleanly", "1", false, nil}, {"Wake on a new mission", "1", true, nil}}},
	}
}

var lineCols = []rgb{blue, orng, purp, aqua, yelw, red}

func newWorld() *world {
	w := &world{r: rand.New(rand.NewSource(7)), num: 897, prs: 1170, merged: 3}
	names := []string{"Echo", "Fives", "Hevy", "Jesse", "Kix", "Tup", "Dogma", "Wolffe", "Bly", "Gree", "Ponds", "Boil"}
	cols := []rgb{0x7fb4ca, 0xf28534, 0xb0b846, 0xd3869b, 0xe9b143, 0x8bba7f, 0xf2594b, 0xa89ad6, 0x6fc3b2, 0xc9a26d, 0xe58fb0, 0x9fc36a}
	for i, n := range names {
		w.crew = append(w.crew, &agent{name: n, shape: i % len(shapes), col: cols[i], harness: []string{"pi", "claude", "codex", "agy"}[i%4], freed: -i * 9})
	}
	for i := range 47 {
		w.mergedAt = append(w.mergedAt, float64(i*w.merged/46))
		w.spend = append(w.spend, 38*float64(i)/48+w.r.Float64()*1.5)
		w.busy = append(w.busy, 2+w.r.Float64()*6)
		w.flow = append(w.flow, [2]float64{1 + float64(w.r.Intn(5)), float64(w.r.Intn(6) / 4)})
	}
	for range 9 {
		w.add()
	}
	for i, n := range []int{1, 2, 1, 1, 1, 0, 2, 0, 1} {
		m := w.ms[i]
		for j := range n {
			s := m.steps[j]
			s.st, s.add, s.del, s.votes = done, 20+w.r.Intn(180), w.r.Intn(50), "yyy"
			s.by = w.crew[(i*2+j)%len(w.crew)]
			for range 6 + w.r.Intn(9) {
				t := &turn{s: s, who: s.by.name, kind: 'd', at: "earlier"}
				s.turns, w.turns = append(s.turns, t), append(w.turns, t)
			}
		}
	}
	for range 60 {
		s := w.ms[w.r.Intn(3)].steps[0]
		w.turns = append(w.turns, &turn{s: s, who: w.crew[w.r.Intn(12)].name, kind: "ddddxd"[w.r.Intn(6)], at: "earlier"})
	}
	w.r.Shuffle(len(w.turns), func(i, j int) { w.turns[i], w.turns[j] = w.turns[j], w.turns[i] })
	for _, s := range []*step{w.ms[0].steps[1], w.ms[3].steps[1]} {
		s.st, s.add, s.del, s.votes, s.by = call, 64, 12, "yyn", w.crew[7]
	}
	w.seedHistory()
	for range 90 {
		w.tick()
	}
	for _, m := range w.ms {
		for _, s := range m.steps {
			if s.st == working {
				s.prog = .1 + w.r.Float64()*.6
			}
		}
	}
	w.toast = ""
	return w
}

func (w *world) seedHistory() {
	for i, m := range w.ms {
		m.hist = nil
		start := []int{4, 0, 14, 9, 19, 38, 22, 41, 31}[i]
		var passed int
		for _, s := range m.steps {
			if s.st == done || s.st == call {
				passed++
			}
		}
		for j := range 47 {
			c := slice{' ', 0, "Not started"}
			if j >= start {
				k := (j - start) * max(1, passed) / (47 - start)
				s := m.steps[min(k, len(m.steps)-1)]
				next := (j + 1 - start) * max(1, passed) / (47 - start)
				who := w.crew[(i*2+k)%12].name
				c = slice{'w', 1 + w.r.Intn(2), who + " worked on " + s.id + ", " + s.title}
				switch {
				case w.r.Intn(28) == 0:
					c.st, c.text = 'x', "The verifiers sent "+s.id+" back to "+who
				case next != k:
					c.st, c.text = 'd', s.id+" passed, "+s.title
				}
				if passed > 0 && m.steps[min(passed, len(m.steps))-1].st == call && j > 38 {
					c = slice{'c', 0, m.steps[passed-1].id + " waited for you"}
				}
			}
			m.hist = append(m.hist, c)
		}
	}
	for i, t := range []string{"Deploy after every merge", "Hide finished missions", "Restart hung captains"} {
		m := &mission{id: fmt.Sprint("old", i), title: t, project: "dotfiles", num: 880 + i*5, pr: fmt.Sprint("PR ", 1131+i*7), merged: true, col: lineCols[i], moved: -1 - i, goal: "Finished earlier today."}
		for j, n := range []string{"Plan it", "Build it", "Prove it live"} {
			s := &step{id: fmt.Sprintf("S%02d", j+1), title: n, m: m, st: done, depth: j, votes: "yyy", by: w.crew[j+i], add: 40 + 9*j, del: 6 * i}
			if j > 0 {
				s.needs = []*step{m.steps[j-1]}
			}
			m.steps = append(m.steps, s)
		}
		end := 16 + i*9
		for j := range 47 {
			c := slice{' ', 0, "Not started"}
			if j > end {
				c.text = "Already merged"
			} else if j == end {
				c = slice{'d', 1, m.pr + " merged"}
			} else if j > i*5+1 {
				c = slice{'w', 1 + j%2, "Working on S" + fmt.Sprintf("%02d", 1+(j-i*5)*3/max(1, end))}
			}
			m.hist = append(m.hist, c)
		}
		m.log = []say{{who: "captain", text: m.pr + " merged. My job here is done.", at: "earlier", born: -999}}
		w.ms = append(w.ms, m)
	}
}

func (w *world) add() {
	all := specs()
	sp := all[w.queue%len(all)]
	w.queue++
	w.num += 3 + w.queue%4*2
	m := &mission{id: fmt.Sprint("m", w.queue), title: sp.title, project: sp.project, goal: sp.goal, num: w.num, col: lineCols[(w.queue-1)%len(lineCols)], moved: w.now}
	depthN := map[int]int{}
	for i, s := range sp.steps {
		x := &step{id: fmt.Sprintf("S%02d", i+1), title: s.title, m: m, attempt: 1, flop: s.flop, speed: .0028 + w.r.Float64()*.002, gate: s.gate, moved: w.now}
		for _, n := range s.needs {
			p := m.steps[n-'1']
			x.needs = append(x.needs, p)
			x.depth = max(x.depth, p.depth+1)
		}
		x.track = depthN[x.depth]
		depthN[x.depth]++
		m.steps = append(m.steps, x)
	}
	m.log = []say{{who: "captain", text: "I have the plan: " + fmt.Sprint(len(m.steps)) + " steps. Starting with " + m.steps[0].title + ".", at: w.clock(), born: w.now}}
	if n := len(w.ms); n > 0 && len(w.ms[0].hist) > 0 {
		for range w.ms[0].hist {
			m.hist = append(m.hist, slice{' ', 0, "Not started"})
		}
	}
	w.ms = append([]*mission{m}, w.ms...)
	if len(w.ms) <= 9 && w.now == 0 {
		w.ms = append(w.ms[1:], m)
	}
}

func (w *world) stamp(mins int) string {
	h := mins / 60 % 24
	ap := "AM"
	if h >= 12 {
		ap = "PM"
	}
	return fmt.Sprintf("%d:%02d %s", (h+11)%12+1, mins%60, ap)
}
func (w *world) minute() int     { return 21*60 + 40 + w.now*10/sliceTicks }
func (w *world) clock() string   { return w.stamp(w.minute()) }
func (w *world) at(i int) string { return w.stamp(24*60 + 21*60 + 40 - 47*10 + i*10) }

func (w *world) calls() (out []*step) {
	for _, m := range w.ms {
		for _, s := range m.steps {
			if s.st == call && !m.paused {
				out = append(out, s)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *step) int { return a.moved - b.moved })
	return
}

func (w *world) working() (n int) {
	for _, a := range w.crew {
		if a.step != nil {
			n++
		}
	}
	return
}

func (w *world) mission(id string) *mission {
	for _, m := range w.ms {
		if m.id == id {
			return m
		}
	}
	return nil
}

func (w *world) step(key string) *step {
	for _, m := range w.ms {
		for _, s := range m.steps {
			if m.id+"/"+s.id == key {
				return s
			}
		}
	}
	return nil
}
func (s *step) key() string { return s.m.id + "/" + s.id }

func (m *mission) say(w *world, who, text string) {
	m.log = append(m.log, say{who, text, w.clock(), w.now})
}

func (s *step) phase() string {
	switch {
	case s.st == checking:
		return "Verifiers are voting"
	case s.prog < .25:
		return "Reading the code"
	case s.prog < .75:
		return "Writing the change"
	}
	return "Running the tests"
}

func (w *world) free(s *step) {
	for _, a := range w.crew {
		if a.step == s {
			a.step, a.freed = nil, w.now
		}
	}
}

func (w *world) mark(s *step, kind byte) {
	for _, t := range s.turns {
		if t.kind == 'w' {
			t.kind = kind
		}
	}
}

func (w *world) pass(s *step, you bool) {
	s.st, s.moved = done, w.now
	n := len(w.flow) - 1
	if you {
		w.flow[n][1]++
	} else {
		w.flow[n][0]++
	}
	w.note(s.m, 'd', s.id+" passed, "+s.title)
}

func (w *world) note(m *mission, st byte, text string) {
	if n := len(m.hist); n > 0 {
		m.hist[n-1] = slice{st, max(1, m.hist[n-1].n), text}
	}
}

func (w *world) tick() {
	w.now++
	if w.now%sliceTicks == 0 {
		for _, m := range w.ms {
			c := slice{' ', 0, "Waiting for a free agent"}
			if m.merged {
				c.text = "Already merged"
			}
			for _, s := range m.steps {
				switch {
				case (s.st == working || s.st == checking) && c.st != 'c':
					c.st, c.n, c.text = 'w', c.n+1, s.by.name+" worked on "+s.id+", "+s.title
				case s.st == call:
					c.st, c.text = 'c', s.id+" waited for you"
				}
			}
			if m.paused {
				c = slice{'p', 0, "Paused by you"}
			}
			m.hist = append(m.hist, c)
		}
		w.mergedAt = append(w.mergedAt, float64(w.merged))
		w.spend = append(w.spend, w.spend[len(w.spend)-1]+float64(w.working())*.11)
		w.busy = append(w.busy, float64(w.working()))
		w.flow = append(w.flow, [2]float64{})
	}
	active := 0
	for _, m := range w.ms {
		left := 0
		for _, s := range m.steps {
			if s.st != done || s.hold > w.now {
				left++
			}
			if m.paused {
				continue
			}
			switch s.st {
			case working:
				s.prog += s.speed
				if (w.now+int(s.speed*1e5))%26 == 0 {
					t := &turn{s: s, who: s.by.name, kind: 'w', at: w.clock()}
					s.turns, w.turns = append(s.turns, t), append(w.turns, t)
				}
				if s.prog >= 1 {
					s.st, s.votes, s.voteAt = checking, "", w.now
					s.add, s.del = 18+w.r.Intn(170), 2+w.r.Intn(40)
				}
			case checking:
				if d := w.now - s.voteAt; d%18 == 0 && d <= 54 {
					v := "y"
					if s.flop && len(s.votes) > 0 {
						v = "n"
					}
					s.votes += v
				} else if d > 66 {
					w.verdict(s)
				}
			}
		}
		if !m.merged && left == 0 {
			m.merged, m.moved = true, w.now
			w.prs++
			w.merged++
			m.pr = fmt.Sprint("PR ", w.prs)
			m.say(w, "captain", m.pr+" merged. My job here is done.")
			w.note(m, 'd', m.pr+" merged")
		}
		if !m.merged {
			active++
		}
	}
	if active < 9 && w.now%30 == 0 {
		w.add()
	}
	if w.now%8 == 0 {
		w.assign()
	}
	if w.undo != nil && w.now > w.toastTo {
		w.undo = nil
	}
	if len(w.ms) > 15 {
		for i, m := range slices.Backward(w.ms) {
			if m.merged && w.now-m.moved > 200 {
				w.ms = slices.Delete(w.ms, i, i+1)
				break
			}
		}
	}
}

func (w *world) verdict(s *step) {
	if s.flop {
		s.flop = false
		s.attempt++
		s.st, s.prog, s.moved = working, .3, w.now
		w.mark(s, 'x')
		w.note(s.m, 'x', "The verifiers sent "+s.id+" back to "+s.by.name)
		s.m.say(w, "captain", "Two of three verifiers sent "+s.id+" back. "+s.by.name+" is on attempt "+fmt.Sprint(s.attempt)+".")
		return
	}
	w.mark(s, 'd')
	w.free(s)
	if s.gate != nil && s.gate.pick < 0 && len(w.calls()) < 4 {
		s.st, s.moved = call, w.now
		w.note(s.m, 'c', s.id+" waited for you")
		s.m.say(w, "captain", s.id+" passed its checks. "+s.gate.q)
		return
	}
	w.pass(s, false)
}

func (w *world) assign() {
	if w.working() >= 9 {
		return
	}
	var a *agent
	for _, x := range w.crew {
		if x.step == nil && w.now-x.freed > 30 && (a == nil || x.freed < a.freed) {
			a = x
		}
	}
	if a == nil {
		return
	}
	for _, m := range slices.Backward(w.ms) {
		for _, s := range m.steps {
			if s.ready(w.now) {
				s.st, s.by, a.step, s.moved = working, a, s, w.now
				return
			}
		}
	}
}

func (w *world) tell(s string, undo func()) {
	w.toast, w.toastTo, w.undo = s, w.now+110, undo
}

func (w *world) approve(ss []*step, opt int) {
	if len(ss) == 0 {
		return
	}
	for _, s := range ss {
		s.hold = w.now + 110
		s.gate.pick = max(0, opt)
		w.pass(s, true)
		t := "Approved."
		if len(s.gate.opts) > 0 {
			t = s.gate.opts[opt][0]
		}
		s.m.say(w, "you", t)
	}
	msg := "Approved " + ss[0].title
	if len(ss) > 1 {
		msg = fmt.Sprintf("Approved %d steps", len(ss))
	} else if len(ss[0].gate.opts) > 0 {
		msg = "You chose: " + ss[0].gate.opts[opt][0]
	}
	w.tell(msg, func() {
		for _, s := range ss {
			s.st, s.gate.pick, s.hold, s.moved = call, -1, 0, w.now
			w.note(s.m, 'c', s.id+" waited for you")
			s.m.say(w, "you", "Undone. I'm still thinking about "+s.id+".")
		}
	})
}

func (w *world) approvable() (out []*step) {
	for _, s := range w.calls() {
		if len(s.gate.opts) == 0 {
			out = append(out, s)
		}
	}
	return
}

func (w *world) sendBack(s *step, why string) {
	s.st, s.prog, s.moved = waiting, .2, w.now
	s.attempt++
	w.note(s.m, 'x', "You sent "+s.id+" back: "+why)
	s.m.say(w, "you", "Sent "+s.id+" back: "+why+".")
	s.m.say(w, "captain", "Understood. The next free agent picks it up with your note.")
	w.tell("Sent back: "+why, nil)
}

func (w *world) pause(m *mission) {
	m.paused = !m.paused
	if m.paused {
		for _, s := range m.steps {
			if s.st == working || s.st == checking {
				w.free(s)
				s.st, s.moved = waiting, w.now
			}
		}
		w.tell("Paused "+m.title, nil)
		return
	}
	w.tell("Resumed "+m.title, nil)
}
