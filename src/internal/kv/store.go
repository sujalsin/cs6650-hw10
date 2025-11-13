package kv

import (
	"context"
	"sync"
	"time"
)

// VersionedValue represents a stored value along with its logical version.
type VersionedValue struct {
	Value   string    `json:"value"`
	Version int64     `json:"version"`
	Updated time.Time `json:"updated"`
}

// Store is an in-memory key-value store with version tracking.
type Store struct {
	mu    sync.RWMutex
	data  map[string]VersionedValue
	clock int64
}

// NewStore creates a new Store instance.
func NewStore() *Store {
	return &Store{
		data: make(map[string]VersionedValue),
	}
}

// Get returns the value for the provided key if present.
func (s *Store) Get(_ context.Context, key string) (VersionedValue, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	val, ok := s.data[key]
	return val, ok
}

// Set updates the value for the provided key and increments the logical clock.
func (s *Store) Set(_ context.Context, key, value string) VersionedValue {
	if key == "" {
		return VersionedValue{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.clock++

	entry := VersionedValue{
		Value:   value,
		Version: s.clock,
		Updated: time.Now().UTC(),
	}

	s.data[key] = entry
	return entry
}

// SetWithVersion updates the value using an externally supplied version, ensuring
// the local logical clock stays monotonic.
func (s *Store) SetWithVersion(_ context.Context, key, value string, version int64) VersionedValue {
	if key == "" {
		return VersionedValue{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	current, ok := s.data[key]
	if ok && current.Version > version {
		// Ignore stale writes.
		return current
	}

	if version > s.clock {
		s.clock = version
	}

	entry := VersionedValue{
		Value:   value,
		Version: version,
		Updated: time.Now().UTC(),
	}

	s.data[key] = entry
	return entry
}

// Snapshot returns a copy of the current key-value map.
func (s *Store) Snapshot() map[string]VersionedValue {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[string]VersionedValue, len(s.data))
	for k, v := range s.data {
		out[k] = v
	}

	return out
}
