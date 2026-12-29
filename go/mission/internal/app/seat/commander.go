package seat

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
)

const (
	CommanderTab = "commander"
	setAsideTab  = "shell"
)

type Commander struct {
	Checkout func(repo string) string
	First    func(session, window string) error
	Rename   func(kind, session, id, label string) error
	Settle   time.Duration
}

func Spool(root, project string) string {
	return filepath.Join(root, "commander", url.PathEscape(strings.ToLower(project)))
}

func CommanderSession(cwd, project string) string {
	pi, _ := harness.Named("pi")
	return filepath.Join(filepath.Dir(pi.NewSession(cwd)), "commander-"+url.PathEscape(strings.ToLower(project))+".jsonl")
}

func CommanderSessions(cwd string) []string {
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(CommanderSession(cwd, "")), "commander-*.jsonl"))
	return files
}

func (s *Seats) OpenCommander(c Commander, session, project, repo string) error {
	spool := Spool(s.Files.Root(), project)
	if CommanderAwake(spool) {
		return nil
	}
	block, open := s.Find(session, "block", CommanderTab)
	if open && s.commands(session, block, spool, c.Settle) {
		return nil
	}
	view, e := s.Layout(session)
	if e != nil {
		return e
	}
	if open {
		if e = c.setAside(session, view, block); e != nil {
			return e
		}
		view, e = s.Layout(session)
	}
	if e != nil {
		return e
	}
	cwd := c.Checkout(repo)
	parts := append([]string{"exec", "env", "-u", "MISSION_ACTOR"}, ledger.ShellWords(ledger.StateEnv(s.Files.Root()))...)
	parts = append(parts, ledger.ShellQuote(s.Exe), "revive", CommanderTab, "--cwd", ledger.ShellQuote(cwd), "--project", ledger.ShellQuote(project))
	window, _, e := s.Tab(session, CommanderTab, CommanderTab, cwd, strings.Join(parts, " "))
	if e != nil {
		return e
	}
	if e = c.First(session, window); e != nil {
		return rexProblem("window move", e)
	}
	return s.Refocus(session, view)
}

func (s *Seats) commands(session, block, spool string, settle time.Duration) bool {
	for deadline := time.Now().Add(settle); ; time.Sleep(settle / 20) {
		child, _, e := programs(s.Rex, session, block)
		argv0 := text(child["argv0"])
		if e != nil || filepath.Base(argv0) == filepath.Base(s.Exe) || CommanderAwake(spool) {
			return true
		}
		if strings.HasPrefix(argv0, "-") || time.Now().After(deadline) {
			return false
		}
	}
}

func (c Commander) setAside(session string, view map[string]any, block string) error {
	if window, layer := Holding(view, block); layer == "" && window != "" {
		if e := c.Rename("window", session, window, setAsideTab); e != nil {
			return rexProblem("window rename", e)
		}
	}
	if e := c.Rename("block", session, block, setAsideTab); e != nil {
		return rexProblem("block rename", e)
	}
	return nil
}

func AttendCommander(spool string) (leave func(), err error) {
	f, err := os.OpenFile(attendance(spool), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func CommanderAwake(spool string) bool {
	f, err := os.OpenFile(attendance(spool), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == syscall.EWOULDBLOCK
}

func attendance(spool string) string { return spool + ".lock" }
