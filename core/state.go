package core

import (
	"fmt"
	"sync"
)

type State struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func NewState() *State {
	return &State{
		data: make(map[string][]byte),
	}
}

func (s *State) Put(k, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	copied := make([]byte, len(v))
	copy(copied, v)
	s.data[string(k)] = copied

	return nil
}

func (s *State) Delete(k []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.data, string(k))
	return nil
}

func (s *State) Get(k []byte) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	key := string(k)
	value, ok := s.data[key]
	if !ok {
		return nil, fmt.Errorf("given key %s not found", key)
	}
	copied := make([]byte, len(value))
	copy(copied, value)
	return copied, nil
}

// Snapshot returns a deep copy of all KV entries for atomic rollback or persistence.
func (s *State) Snapshot() map[string][]byte {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := make(map[string][]byte, len(s.data))
	for k, v := range s.data {
		copied := make([]byte, len(v))
		copy(copied, v)
		snap[k] = copied
	}
	return snap
}

// Restore replaces the KV map from a snapshot.
func (s *State) Restore(snap map[string][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.data = make(map[string][]byte, len(snap))
	for k, v := range snap {
		copied := make([]byte, len(v))
		copy(copied, v)
		s.data[k] = copied
	}
}
