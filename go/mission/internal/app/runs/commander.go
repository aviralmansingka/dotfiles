package runs

import (
	"os"
	"path/filepath"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
)

const personaFile = ".pi/agent/extensions/interactive-subagents/agents/mission-commander.md"

func (s Waker) Commander(cwd, project string) (Revived, error) {
	if project == "" {
		return Revived{}, mission.Problem("usage", "the commander needs its project: mission revive commander --cwd DIR --project NAME")
	}
	spool := seat.Spool(s.Files.Root(), project)
	if e := os.MkdirAll(spool, 0o700); e != nil {
		return Revived{}, e
	}
	pi, _ := harness.Named("pi")
	out := Revived{Harness: "pi", Session: seat.CommanderSession(cwd, project), Env: append(noRun(seat.CommanderTab, ""), "MISSION_SPOOL="+spool, "MISSION_PROJECT="+project)}
	out.Argv = []string{pi.Binary, "--session", out.Session, "--exclude-tools", "edit,write"}
	home, _ := os.UserHomeDir()
	if text, e := os.ReadFile(filepath.Join(home, personaFile)); e == nil {
		out.Argv = append(out.Argv, "--append-system-prompt", harness.Persona(string(text)))
	}
	return out, nil
}
