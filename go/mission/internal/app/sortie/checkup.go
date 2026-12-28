package sortie

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
)

const (
	turnFile  = "turn"
	turnBusy  = "busy"
	checkFile = "check.json"
)

type Checkups struct {
	Recovery
	Every time.Duration
}

func checkupDir(files artifacts.Files, r mission.Record, sortie int) (string, error) {
	return files.Path(r.Mission.Repo, r.Mission.Slug, "artifacts", fmt.Sprintf("sortie-%d", sortie), "checkups")
}

func (s Checkups) Look(now time.Time) error {
	records, e := s.Ledger.List()
	if e != nil {
		return e
	}
	var errs []error
	for _, r := range records {
		if _, ok := s.commanded(r); !ok || !r.State.AwaitsOutside() {
			continue
		}
		if e := s.look(r, now); e != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Handle, e))
		}
	}
	return errors.Join(errs...)
}

func (s Checkups) look(r mission.Record, now time.Time) error {
	dir, e := checkupDir(s.Files, r, r.State.Sortie)
	if e != nil {
		return e
	}
	every := r.CheckEvery(s.Every)
	if every == 0 {
		return s.plan(r, mission.Checkup{})
	}
	turn, e := os.Stat(filepath.Join(dir, turnFile))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	state, e := os.ReadFile(filepath.Join(dir, turnFile))
	if e != nil || strings.TrimSpace(string(state)) == turnBusy {
		return e
	}
	check := filepath.Join(dir, checkFile)
	if _, e := os.Stat(check); !os.IsNotExist(e) {
		return e
	}
	since, _ := r.State.Waits()
	last := turn.ModTime()
	for _, at := range []string{since, r.State.LastCheck()} {
		if t, e := time.Parse(time.RFC3339Nano, at); e == nil && t.After(last) {
			last = t
		}
	}
	next := last.Add(every)
	if now.Before(next) {
		return s.plan(r, mission.Checkup{Next: stamp(next)})
	}
	data, e := json.Marshal(map[string]string{"handle": r.Handle, "text": CheckOrders(r)})
	if e != nil {
		return e
	}
	if e = s.plan(r, mission.Checkup{At: stamp(now), Next: stamp(now.Add(every))}); e != nil {
		return e
	}
	return s.Files.Write(check, data)
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (s Checkups) plan(r mission.Record, to mission.Checkup) error {
	return s.record(r.Handle, func(current *mission.Record) bool { return current.State.PlanCheck(to) })
}

func (s Checkups) Checked(h, note, actor string) (ledger.RecordView, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return ledger.RecordView{}, e
	}
	if e = ledger.OwnCaptain(r, actor, "record a check of"); e != nil {
		return ledger.RecordView{}, e
	}
	if e = s.record(h, func(current *mission.Record) bool { return current.State.CheckFound(ledger.TrimNote(note)) }); e != nil {
		return ledger.RecordView{}, e
	}
	r, e = s.Ledger.Load(h)
	return ledger.View(r), e
}

func (s Checkups) record(h string, change func(*mission.Record) bool) error {
	_, e := s.Ledger.Records.Update(h, s.Ledger.Writer+": timed check", func(r *mission.Record) error {
		if !change(r) {
			return mission.ErrNoWrite
		}
		return nil
	})
	return e
}

func CheckOrders(r mission.Record) string {
	var b strings.Builder
	since, note := r.State.Waits()
	fmt.Fprintf(&b, "Timed check of %s. No person wrote this.\n\nGoal: %s\n", r.Handle, r.Mission.Goal)
	if r.State.Status == mission.StatusParked {
		target := ""
		if r.State.Parked != nil {
			target = r.State.Parked.Target
		}
		fmt.Fprintf(&b, "The mission is parked and waits for %s", target)
	} else {
		fmt.Fprintf(&b, "The mission is merging: %s", r.MergeWait())
		if url := r.State.PullRequestURL(); url != "" {
			fmt.Fprintf(&b, ". Pull request: %s", url)
		}
	}
	if at, e := time.Parse(time.RFC3339Nano, since); e == nil {
		fmt.Fprintf(&b, ". It has waited since %s", at.UTC().Format("2006-01-02 15:04 UTC"))
	}
	b.WriteString(".\n")
	if r.State.Question != "" {
		b.WriteString("Your question to the general has no answer yet. Do not ask it again.\n")
	}
	if note != "" {
		fmt.Fprintf(&b, "Your note then: %s\n", note)
	}
	if c := r.State.Checkup; c != nil && c.Found != "" {
		fmt.Fprintf(&b, "Your last check found: %s\n", c.Found)
	}
	b.WriteString("\nLook now, with your own commands, whether you have what you need to go on. ")
	if r.State.Status == mission.StatusParked {
		fmt.Fprintf(&b, "If you do, run `mission unpark %s --note TEXT` and go on in this turn. ", r.Handle)
	} else if r.State.PullRequestURL() == "" || r.State.PullRequestFailed() {
		fmt.Fprintf(&b, "First run `%s` to open the pull request or push the branch again. ", mission.PullRequestCommand(r.Handle))
	} else {
		fmt.Fprintf(&b, "Do whatever brings the pull request closer to its merge: `mission fix %s --text TEXT` for a conflict, a failed check or requested changes, or the repository's closeout step. ", r.Handle)
	}
	b.WriteString("If nothing changed, do not post, reply or ask. End your turn with one line that says what you found; the ledger keeps it.")
	return b.String()
}
