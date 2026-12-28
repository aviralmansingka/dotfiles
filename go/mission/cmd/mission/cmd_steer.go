package main

import (
	"context"
	"os"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func delegatedAction(cmd string, a Args) (mission.Action, bool) {
	action := mission.Action(cmd + mission.DelegatedSuffix)
	_, known := mission.Permissions[action]
	return action, known && cmd != "start" && a.Get("source") != ""
}

func messageID(name, raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(raw, "#"), 10, 64)
	if err != nil || id <= 0 {
		return 0, mission.Problem("usage", "%s must be a message id", name)
	}
	return id, nil
}

func cmdSteer(cmd string, a Args, s *app) (any, error) {
	source, err := messageID("--source", a.Get("source"))
	if err != nil {
		return nil, err
	}
	sender, err := ledger.Actor(busProfile(a))
	if err != nil {
		return nil, err
	}
	store, err := s.Bus()
	if err != nil {
		return nil, err
	}
	in := delegate.SteerInput{Sender: sender, Source: source, Action: cmd, Mission: a.At(1), Text: a.Get("note"), Project: os.Getenv("MISSION_PROJECT")}
	switch cmd {
	case mission.OrderAnswer:
		if in.Question, err = messageID("the decision", a.At(1)); err != nil {
			return nil, err
		}
		in.Text = strings.Join(a.Pos[2:], " ")
		for _, raw := range a.Flags["pick"] {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return nil, mission.Problem("usage", "--pick must be an option's number")
			}
			in.Picks = append(in.Picks, n)
		}
	case mission.OrderAccept:
		in.Target = a.At(2)
	case mission.OrderRetry:
		var rest []string
		if in.Mission, in.Target, rest = stepArgs(a); len(rest) != 0 {
			return nil, mission.Problem("usage", "retry takes REPO/SLUG and one step or checkpoint")
		}
	case mission.OrderReopen:
		in.Scratch = a.Get("from") == "scratch"
	}
	if in.Mission == "" && cmd != mission.OrderAnswer {
		return nil, mission.Problem("usage", "%s needs a mission: mission --as commander %s REPO/SLUG --source MESSAGE", cmd, cmd)
	}
	return s.steerer(store).Steer(context.Background(), in)
}

func cmdAnswer(a Args, _ *app) (any, error) {
	return nil, mission.Problem("usage", "answer carries the general's word: mission --as commander answer DECISION [TEXT] [--pick N] --source MESSAGE; the general replies to the decision instead")
}

func ownRetry(a Args, s *app, handle, step string) error {
	if role, _ := mission.RoleOf(busProfile(a)); role != mission.RoleCommander {
		return nil
	}
	r, err := s.ledger().Load(handle)
	if err != nil {
		return err
	}
	for _, cp := range r.Mission.Checkpoints {
		if cp.After == step && r.State.Checkpoints[cp.ID].Status == mission.CheckpointPending {
			return mission.Problem("forbidden", "%s waits for the general at %s; send it back only on the general's word: mission --as commander retry %s %s --source MESSAGE", step, cp.ID, handle, step)
		}
	}
	return nil
}
