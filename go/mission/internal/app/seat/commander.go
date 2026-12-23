package seat

import (
	"net/url"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
)

const CommanderTab = "commander"

type Commander struct {
	Checkout func(repo string) string
	First    func(session, window string) error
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
	if _, alive := s.Find(session, "block", CommanderTab); alive {
		return nil
	}
	view, e := s.Layout(session)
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
