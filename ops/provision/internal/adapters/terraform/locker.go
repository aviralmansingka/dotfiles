package terraform

import (
	"sort"
	"sync"
)

type KeyedLocker interface {
	Lock(keys ...string) (unlock func())
}

func NewKeyedLocker() KeyedLocker {
	return &keyedLocker{gates: map[string]*sync.Mutex{}}
}

type keyedLocker struct {
	mu    sync.Mutex
	gates map[string]*sync.Mutex
}

func (l *keyedLocker) Lock(keys ...string) func() {
	ordered := uniqueSorted(keys)
	for _, key := range ordered {
		l.gate(key).Lock()
	}
	return func() {
		for i := len(ordered) - 1; i >= 0; i-- {
			l.gate(ordered[i]).Unlock()
		}
	}
}

func (l *keyedLocker) gate(key string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	if mutex, ok := l.gates[key]; ok {
		return mutex
	}
	mutex := &sync.Mutex{}
	l.gates[key] = mutex
	return mutex
}

func uniqueSorted(keys []string) []string {
	seen := make(map[string]struct{}, len(keys))
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
