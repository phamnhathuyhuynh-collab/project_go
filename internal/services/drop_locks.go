package services

import "sync"

// dropLocks conserve uniquement les verrous utilisés ou attendus.
// Le verrou du registre protège la map, jamais les opérations SQL.
type dropLocks struct {
	mu      sync.Mutex
	entries map[int64]*dropLock
}

type dropLock struct {
	mu   sync.Mutex
	refs int
}

// lock retourne une fonction à appeler exactement une fois, avec defer.
func (l *dropLocks) lock(dropID int64) func() {
	l.mu.Lock()
	if l.entries == nil {
		l.entries = make(map[int64]*dropLock)
	}
	entry := l.entries[dropID]
	if entry == nil {
		entry = &dropLock{}
		l.entries[dropID] = entry
	}
	// Compter les détenteurs ET les goroutines qui attendent le verrou.
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.entries, dropID)
		}
		l.mu.Unlock()
	}
}
