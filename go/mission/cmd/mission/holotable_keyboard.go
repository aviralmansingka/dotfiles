package main

import (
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

func (k *rexKeyboard) Show(on bool) {
	turn := k.latest.Add(1)
	k.mu.Lock()
	defer k.mu.Unlock()
	if turn != k.latest.Load() {
		return
	}
	place, err := runrail.Locate(k.rex, k.block, k.session)
	if err != nil {
		return
	}
	list, err := k.rex.Call("client.list", map[string]any{"session_id": place.Session, "kinds": []any{"app"}})
	if err != nil {
		return
	}
	action := "client.keyboard.hide"
	if on {
		action = "client.keyboard.show"
	}
	clients, _ := list["clients"].([]any)
	var asked sync.WaitGroup
	for _, c := range clients {
		client, _ := c.(map[string]any)
		id, _ := client["client_id"].(string)
		if id == "" {
			continue
		}
		asked.Go(func() {
			k.rex.Call("client.perform", map[string]any{"client_id": id, "action": action, "timeout_ms": keyboardTimeoutMs})
		})
	}
	asked.Wait()
}
