package holotable

import (
	"context"
	"fmt"
	"time"

	"mission.local/prototype/internal/app/spend"
	"mission.local/prototype/internal/ports/usage"
)

var DemoRates = spend.Rates{
	"demo-large": {Input: 5, Output: 25, CacheRead: 0.5, CacheWrite: 6},
	"demo-small": {Input: 1, Output: 5, CacheRead: 0.1, CacheWrite: 1.2},
}

type demoLane struct {
	actor, harness, model, machine, mission, step string
	thread                                        int64
	daysAgo, startMin                             int
	turns                                         []int
	open                                          bool
}

func demoLanes(nowMin int) []demoLane {
	lanes := []demoLane{
		{"aviral/captain-demo", "claude", "demo-large", "lab", "dotfiles/demo", "S01", 0, 0, nowMin - 106, []int{9, 12, 8, 6}, false},
		{"aviral/trooper-demo-1", "pi", "demo-small", "lab", "dotfiles/demo", "S02", 0, 0, nowMin - 52, []int{6, 9, 12, 14, 11}, true},
		{"aviral/trooper-demo-2", "claude", "demo-small", "lab", "dotfiles/demo", "S02", 0, 0, nowMin - 17, []int{5, 6, 6}, true},
		{"aviral/cody", "claude", "demo-large", "cloud", "mohzi/soc2", "S01", 0, 0, nowMin - 121, []int{12, 14, 15}, false},
		{"aviral/cody", "claude", "demo-large", "cloud", "mohzi/soc2", "S02", 0, 0, nowMin - 22, []int{7, 8, 7}, true},
		{"aviral/trooper-demo-1", "claude", "demo-large", "lab", "dotfiles/rex-tabs", "S01", 0, 2, 600, []int{12, 14, 11, 13, 9, 12}, false},
		{"aviral/trooper-demo-2", "pi", "demo-small", "lab", "dotfiles/rex-tabs", "S02", 0, 3, 850, []int{20, 22, 21}, false},
		{"aviral/judge-demo", "codex", "demo-small", "lab", "dotfiles/rex-tabs", "S03", 0, 3, 940, []int{9}, false},
		{"aviral/cody", "claude", "demo-small", "cloud", "mohzi/vendors", "S01", 0, 5, 570, []int{30, 33, 33}, false},
	}
	for i, start := range []int{130, 115, 92, 70, 48, 31, 12, 8, 4, 2} {
		actor := "aviral/captain-demo"
		if i%3 == 1 {
			actor = "aviral/commander"
		}
		lanes = append(lanes, demoLane{actor, "claude", "demo-small", "lab", "", "", int64(100 + i), 0, nowMin - start, []int{2}, false})
	}
	return lanes
}

func SeedDemoClones(ctx context.Context, u usage.Store, at time.Time) error {
	day := dayStart(at.In(time.Local))
	nowMin := int(at.Sub(day).Minutes())
	var turns []usage.Turn
	for li, l := range demoLanes(nowMin) {
		session := fmt.Sprintf("demo-%02d", li)
		start := day.AddDate(0, 0, -l.daysAgo).Add(time.Duration(l.startMin) * time.Minute)
		for i, mins := range l.turns {
			end := start.Add(time.Duration(mins) * time.Minute)
			open := l.open && i == len(l.turns)-1
			if open {
				end = at
			}
			grow := int64(i + 1)
			turns = append(turns, usage.Turn{
				Key: usage.Key(l.harness, session, i), Actor: l.actor, Harness: l.harness, Model: l.model, Session: session, Seq: i,
				Machine: l.machine, Thread: l.thread, Mission: l.mission, Step: l.step, Prompt: fmt.Sprintf("demo turn %d", i+1),
				Started: start.UTC(), Ended: end.UTC(), Open: open,
				Input: 40_000 * grow, Output: 6_000 * int64(mins), CacheRead: 450_000 * grow, CacheWrite: 30_000, NoCacheWrite: l.harness == "codex",
			})
			start = end.Add(time.Minute)
		}
	}
	return u.RecordUsage(ctx, turns)
}
