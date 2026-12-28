package main

import (
	"strings"
	"sync"
	"sync/atomic"

	"mission.local/prototype/internal/ui/runrail"
)

const keyboardTimeoutMs = 2000

type rexKeyboard struct {
	rex            runrail.Rex
	block, session string
	latest         atomic.Int64
	mu             sync.Mutex
}

func (k *rexKeyboard) Show(on bool) (refused bool) {
	turn := k.latest.Add(1)
	k.mu.Lock()
	defer k.mu.Unlock()
	if turn != k.latest.Load() {
		return false
	}
	place, err := runrail.Locate(k.rex, k.block, k.session)
	if err != nil {
		return false
	}
	list, err := k.rex.Call("client.list", map[string]any{"session_id": place.Session, "kinds": []any{"app"}})
	if err != nil {
		return false
	}
	action := "client.keyboard.hide"
	if on {
		action = "client.keyboard.show"
	}
	clients, _ := list["clients"].([]any)
	var asked sync.WaitGroup
	var did, refusals atomic.Int64
	for _, c := range clients {
		client, _ := c.(map[string]any)
		id, _ := client["client_id"].(string)
		if id == "" {
			continue
		}
		asked.Go(func() {
			_, err := k.rex.Call("client.perform", map[string]any{"client_id": id, "action": action, "timeout_ms": keyboardTimeoutMs})
			switch {
			case err == nil:
				did.Add(1)
			case strings.Contains(err.Error(), "refused") && !strings.Contains(err.Error(), "connection refused"):
				refusals.Add(1)
			}
		})
	}
	asked.Wait()
	return did.Load() == 0 && refusals.Load() > 0
}
