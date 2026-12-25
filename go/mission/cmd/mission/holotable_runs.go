package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/adapters/rex"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ui/holotable"
	"mission.local/prototype/internal/ui/runrail"
)

type holotableRuns struct {
	vault   string
	profile string
	rex     runrail.Rex
	exe     string
	env     func(string) string
	attempt func(handle string) (cwd, machine, here string, err error)
}

func newHolotableRuns(vault, profile string) holotableRuns {
	exe, _ := os.Executable()
	r := holotableRuns{vault: vault, profile: profile, rex: rex.CLI{}, exe: exe, env: os.Getenv}
	r.attempt = r.attemptDir
	return r
}

func runHandle(msg bus.Message) string {
	if h := msg.Labels["mission.handle"]; h != "" {
		return h
	}
	if rest, ok := strings.CutPrefix(msg.Channel, "m/"); ok && strings.Count(rest, "/") == 1 {
		return rest
	}
	return ""
}

func (r holotableRuns) Workdir(msg bus.Message) (string, error) {
	handle := runHandle(msg)
	if handle == "" {
		return "", nil
	}
	cwd, machine, here, err := r.attempt(handle)
	if err != nil || cwd == "" {
		return "", nil
	}
	if machine != "" && machine != here {
		return "", fmt.Errorf("%s runs on %s; this is %s, so commands run here", handle, machine, here)
	}
	if _, err := os.Stat(cwd); err != nil {
		return "", fmt.Errorf("%s's worktree %s is gone, so commands run here", handle, cwd)
	}
	return cwd, nil
}

func (r holotableRuns) attemptDir(handle string) (cwd, machine, here string, err error) {
	s, err := loadApp(r.vault, "holotable")
	if err != nil {
		return "", "", "", err
	}
	rec, err := s.ledger().Load(handle)
	if err != nil {
		return "", "", "", err
	}
	for i := len(rec.State.Attempts) - 1; i >= 0; i-- {
		if a := rec.State.Attempts[i]; a.Cwd != "" {
			return a.Cwd, a.Machine, s.Git.Machine(), nil
		}
	}
	return "", "", s.Git.Machine(), nil
}

func (r holotableRuns) Run(req holotable.RunRequest) (string, error) {
	place, err := runrail.Locate(r.rex, r.env("REX_BLOCK"), r.env("REX_SESSION"))
	if err != nil {
		return "", err
	}
	shell := seat.LoginShell()
	l := runrail.Launcher{
		Terms:       runrail.Shells{Rex: r.rex, Place: place, Shell: shell},
		SpecDir:     filepath.Join(stateHome(r.env), "mission", "runs"),
		RailCommand: r.railCommand(shell),
		Sleep:       time.Sleep,
		Now:         time.Now,
	}
	return l.Launch(runrail.Spec{
		Label: runrail.Label(req.Message), Message: req.Message, Thread: req.Thread, Channel: req.Channel, Cwd: req.Cwd, Shell: shell,
		Scripts: req.Scripts, Place: place, Float: runrail.DefaultFloat, Rail: runrail.DefaultRail,
	})
}

func (r holotableRuns) railCommand(shell string) func(string) []string {
	return func(spec string) []string {
		parts := append([]string{"exec", "env"}, ledger.ShellWords(ledger.StateEnv(r.vault))...)
		if r.profile != "" {
			parts = append(parts, ledger.ShellQuote("MISSION_ACTOR="+r.profile))
		}
		parts = append(parts, ledger.ShellQuote(r.exe), "holotable", "rail", ledger.ShellQuote(spec))
		return []string{shell, "-l", "-c", strings.Join(parts, " ")}
	}
}

func stateHome(env func(string) string) string {
	if d := env("XDG_STATE_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state")
}

func cmdHolotableRail(a Args, specPath string) int {
	spec, err := runrail.ReadSpec(specPath)
	if err != nil {
		return emit(nil, mission.Problem("usage", "%v", err))
	}
	if !terminal() {
		return emit(nil, mission.Problem("usage", "the run rail draws in a terminal; holotable opens it in a Rex float"))
	}
	actor, err := ledger.Actor(busProfile(a))
	if err != nil {
		return emit(nil, err)
	}
	ctx := context.Background()
	post := func(channel string, re int64, text string) error {
		s, err := openBus(ctx)
		if err != nil {
			return ledger.BusError(err)
		}
		defer s.Close()
		_, err = s.Post(ctx, bus.PostInput{Channel: channel, Re: re, Author: actor, Text: text})
		return err
	}
	exits, err := os.MkdirTemp("", "mission-run-")
	if err != nil {
		return emit(nil, err)
	}
	defer os.RemoveAll(exits)
	shells := runrail.Shells{Rex: rex.CLI{}, Place: spec.Place, Shell: spec.Shell, Exits: exits}
	m := runrail.New(spec, shells, post, time.Now)
	if _, err := tea.NewProgram(m).Run(); err != nil {
		return emit(nil, err)
	}
	os.RemoveAll(exits)
	if m.CloseOwn {
		if block := os.Getenv("REX_BLOCK"); block != "" {
			shells.Close(runrail.Layer{Block: block})
		}
	}
	return 0
}
