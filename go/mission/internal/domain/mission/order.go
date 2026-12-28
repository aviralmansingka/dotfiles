package mission

import (
	"fmt"
	"slices"
)

const DelegatedSuffix = "_delegated"

const (
	OrderAnswer = "answer"
	OrderAccept = "accept"
	OrderRetry  = "retry"
	OrderStop   = "stop"
	OrderResume = "resume"
	OrderReopen = "reopen"
	OrderUnpark = "unpark"
	OrderCancel = "cancel"
)

var (
	OrderActions = []string{OrderAnswer, OrderAccept, OrderRetry, OrderStop, OrderResume, OrderReopen, OrderUnpark, OrderCancel}
	courseOrders = []string{OrderStop, OrderResume, OrderReopen, OrderUnpark, OrderCancel}
)

type Order struct {
	Action  string `yaml:"action" json:"action"`
	Target  string `yaml:"target,omitempty" json:"target,omitempty"`
	By      string `yaml:"by" json:"by"`
	Through string `yaml:"through" json:"through"`
	Message int64  `yaml:"message" json:"message"`
	Note    string `yaml:"note,omitempty" json:"note,omitempty"`
	Pick    string `yaml:"pick,omitempty" json:"pick,omitempty"`
	At      string `yaml:"at" json:"at"`
}

func (o Order) Voice() string { return fmt.Sprintf("%s through Cody (message %d)", o.By, o.Message) }

func (s State) OrderFrom(message int64) *Order {
	for i := range s.Orders {
		if s.Orders[i].Message == message {
			return &s.Orders[i]
		}
	}
	return nil
}

func (s *State) Carry(o *Order) error {
	if o == nil {
		return nil
	}
	if old := s.OrderFrom(o.Message); old != nil {
		return Problem("already_used", "message #%d was already used on this mission to %s", o.Message, old.Action)
	}
	if slices.ContainsFunc(s.Sorties, func(so Sortie) bool { return so.Request == o.Message }) {
		return Problem("already_used", "message #%d was already used to start this mission", o.Message)
	}
	if slices.Contains(courseOrders, o.Action) {
		for _, old := range s.Orders {
			if old.Message > o.Message && slices.Contains(courseOrders, old.Action) {
				return Problem("stale_request", "message #%d is older than message #%d, which already made the general's choice to %s", o.Message, old.Message, old.Action)
			}
		}
	}
	carried := *o
	carried.At = Now()
	s.Orders = append(slices.Clip(s.Orders), carried)
	return nil
}

func (s State) Answered(decision string) *Event {
	if decision == "" {
		return nil
	}
	for i := range s.Attempts {
		for j := range s.Attempts[i].Events {
			if ev := &s.Attempts[i].Events[j]; ev.Type == "decision" && ev.Decision == decision {
				return ev
			}
		}
	}
	return nil
}
