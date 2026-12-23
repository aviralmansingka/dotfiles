package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/adapters/transcript"
	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/app/spend"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/usage"
)

const usageHelp = `Usage and cost (the same bus store):
  mission usage [--since DUR|all] [--actor ID] [--mission HANDLE] [--limit N]
      List agent turns oldest first: who ran, where, tokens in, out, cache
      read and cache write, time and cost. Cost uses the per-model rates in
      $MISSION_RATES or $XDG_CONFIG_HOME/mission/rates.yaml
      (models: {NAME: {input, output, cache_read, cache_write}} in dollars per
      million tokens), else the harness's own cost (pi), else "-". --since
      takes a duration (90m, 24h) or days (7d); the default is 24h.
  mission usage sync
      Record the turns of every trooper, captain and commander session whose
      harness transcript is on this machine; a running attempt's last turn is marked open and grows on
      the next sync. mission dispatch and an open holotable do this by
      themselves every minute, for the sessions on their machine.
`

type usageRow struct {
	usage.Turn
	USD   float64 `json:"usd"`
	Basis string  `json:"priced_by"`
}

type usageReport struct {
	Turns  []usageRow `json:"turns"`
	Tokens int64      `json:"tokens"`
	USD    float64    `json:"usd"`
	Agent  string     `json:"agent_time"`
}

var basisNames = map[spend.Basis]string{spend.Unpriced: "none", spend.Rated: "rates", spend.HarnessPriced: "harness"}

func cmdUsage(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		return emit(map[string]string{"usage": usageHelp}, nil)
	}
	ctx := context.Background()
	store, err := openBus(ctx)
	if err != nil {
		return emit(nil, ledger.BusError(err))
	}
	defer store.Close()
	switch a.At(1) {
	case "sync":
		s, err := loadApp(statePath(a), "mission usage sync")
		if err != nil {
			return emit(nil, err)
		}
		sources, err := s.usageSources()
		if err != nil {
			return emit(nil, err)
		}
		synced, err := collector(store).Sync(ctx, sources)
		return emit(synced, err)
	case "":
	default:
		return emit(nil, mission.Problem("usage", "mission usage [sync] [--since DUR|all] [--actor ID] [--mission HANDLE] [--limit N]"))
	}
	f, err := usageFilter(a, time.Now())
	if err != nil {
		return emit(nil, err)
	}
	turns, err := store.Usage(ctx, f)
	if err != nil {
		return emit(nil, ledger.BusError(err))
	}
	rates, err := spend.LoadRates(spend.RatesPath())
	if err != nil {
		return emit(nil, err)
	}
	return emit(report(turns, rates), nil)
}

func usageFilter(a Args, now time.Time) (usage.Filter, error) {
	f := usage.Filter{Actor: a.Get("actor"), Mission: a.Get("mission")}
	since := a.Get("since")
	if since == "" {
		since = "24h"
	}
	if since != "all" {
		d, err := lookback(since)
		if err != nil {
			return f, mission.Problem("usage", "--since %q: want a duration like 90m or 24h, days like 7d, or all", since)
		}
		f.Since = now.Add(-d)
	}
	if l := a.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			return f, mission.Problem("usage", "--limit %q: want a positive number", l)
		}
		f.Limit = n
	}
	return f, nil
}

func lookback(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("bad days")
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("bad duration")
	}
	return d, nil
}

func report(turns []usage.Turn, rates spend.Rates) usageReport {
	r := usageReport{Turns: []usageRow{}}
	var agent time.Duration
	for _, t := range turns {
		p := rates.Price(t)
		r.Turns = append(r.Turns, usageRow{Turn: t, USD: p.USD, Basis: basisNames[p.Basis]})
		r.Tokens += t.Tokens()
		r.USD += p.USD
		agent += t.Duration()
	}
	r.Agent = agent.Round(time.Second).String()
	return r
}

func (r usageReport) lines() []string {
	if len(r.Turns) == 0 {
		return []string{"no usage recorded in this window"}
	}
	out := []string{fmt.Sprintf("%-16s %-22s %-24s %8s %8s %9s %9s %8s %9s", "STARTED", "ACTOR", "MISSION/STEP", "IN", "OUT", "CACHE R", "CACHE W", "TIME", "COST")}
	for _, t := range r.Turns {
		where := t.Mission
		if t.Step != "" {
			where += " " + t.Step
		}
		if where == "" && t.Thread != 0 {
			where = "#" + strconv.FormatInt(t.Thread, 10)
		}
		cw := tokens(t.CacheWrite)
		if t.NoCacheWrite {
			cw = "-"
		}
		cost := "-"
		if t.Basis != "none" {
			cost = fmt.Sprintf("$%.2f", t.USD)
		}
		if t.Open {
			cost += "+"
		}
		out = append(out, fmt.Sprintf("%-16s %-22s %-24s %8s %8s %9s %9s %8s %9s",
			t.Started.Local().Format("Jan 02 15:04"), clip(t.Actor, 22), clip(where, 24),
			tokens(t.Input), tokens(t.Output), tokens(t.CacheRead), cw, t.Duration().Round(time.Second), cost))
	}
	return append(out, fmt.Sprintf("%d turns · %s tokens · %s agent time · $%.2f", len(r.Turns), tokens(r.Tokens), r.Agent, r.USD))
}

func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func collector(store usage.Store) spend.Collector {
	return spend.Collector{Store: store, Parse: transcript.Parse}
}

func transcriptFile(name, cwd, session string) string {
	h, err := harness.Named(name)
	if err != nil {
		return ""
	}
	return h.TranscriptPattern(cwd, session)
}

func (s *app) usageSources() ([]spend.Source, error) {
	records, err := s.ledger().List()
	if err != nil {
		return nil, err
	}
	repos, err := s.Store.Repos()
	if err != nil {
		return nil, err
	}
	out := spend.CrewSources(records, ledger.User(), transcriptFile)
	checkout, machine := s.commander().Checkout, s.Git.Machine()
	folders := []string{checkout("")}
	for _, r := range repos {
		if r.Bindings[machine] != "" {
			folders = append(folders, checkout(r.Slug))
		}
	}
	slices.Sort(folders)
	for _, cwd := range slices.Compact(folders) {
		for _, file := range seat.CommanderSessions(cwd) {
			out = append(out, spend.Source{Actor: ledger.User() + "/commander", Harness: "pi", Session: file, Machine: machine, File: file})
		}
	}
	return out, nil
}

func followUsage(ctx context.Context, s *app, store usage.Store, report func(error)) {
	collector(store).Follow(ctx, s.usageSources, time.Minute, report)
}

func recordDispatched(store dispatchBus, machine string) func(context.Context, dispatchapp.Ran) {
	c := collector(store)
	return func(ctx context.Context, r dispatchapp.Ran) {
		src := spend.Source{Actor: r.Actor, Harness: r.Harness, Session: r.Session, Thread: r.Thread, Machine: machine,
			File: transcriptFile(r.Harness, r.Cwd, r.Session)}
		if _, err := c.Collect(ctx, src); err != nil {
			fmt.Fprintf(os.Stderr, "mission dispatch: usage of %s: %v\n", r.Actor, err)
		}
	}
}
