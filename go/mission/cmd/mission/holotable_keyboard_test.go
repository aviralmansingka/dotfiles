package main

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
)

type keyboardRex struct {
	mu   sync.Mutex
	down bool
	off  bool
	did  []string
}

func (r *keyboardRex) Call(method string, a map[string]any) (map[string]any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.down {
		return nil, errors.New("no Rex server")
	}
	switch method {
	case "target.resolve":
		return map[string]any{"results": []any{map[string]any{"target": map[string]any{"session_id": "session:1"}}}}, nil
	case "session.view":
		return map[string]any{"windows": []any{map[string]any{"window_id": "window:1", "layers": []any{map[string]any{"blocks": []any{map[string]any{"block_id": "block:1"}}}}}}}, nil
	case "client.list":
		if a["session_id"] != "session:1" || !reflect.DeepEqual(a["kinds"], []any{"app"}) {
			return nil, errors.New("asked for other clients")
		}
		return map[string]any{"clients": []any{map[string]any{"client_id": "client:mac"}, map[string]any{"client_id": "client:phone"}}}, nil
	case "client.perform":
		if a["client_id"] == "client:mac" {
			return nil, errors.New("not_supported")
		}
		if r.off {
			return nil, errors.New("refused: Remote Control is off")
		}
		r.did = append(r.did, a["client_id"].(string)+" "+a["action"].(string))
		return map[string]any{}, nil
	}
	return nil, errors.New("unexpected " + method)
}

func (r *keyboardRex) Run(...string) ([]byte, error) { return nil, errors.New("not used") }

func TestKeyboardAsksThePhoneOnThisSession(t *testing.T) {
	r := &keyboardRex{}
	k := &rexKeyboard{rex: r, block: "block:1"}
	k.Show(true)
	k.Show(false)
	if want := []string{"client:phone client.keyboard.show", "client:phone client.keyboard.hide"}; !slices.Equal(r.did, want) {
		t.Fatalf("rex did %v, want %v", r.did, want)
	}
	r.off = true
	if !k.Show(true) {
		t.Fatal("a refusal was not reported")
	}
	r.down = true
	if k.Show(true) {
		t.Fatal("a missing Rex server counts as a refusal")
	}
}
