package cluster

import (
	"context"
	"errors"
	"time"

	"cs6650/hw10/internal/kv"
)

// Follower applies replication updates received from the leader and serves local reads.
type Follower struct {
	NodeID     string
	Store      *kv.Store
	ApplyDelay time.Duration
	ReadDelay  time.Duration
}

// ApplyReplication updates the follower store with a new version after applying the required delay.
func (f *Follower) ApplyReplication(ctx context.Context, req ReplicationRequest) (kv.VersionedValue, error) {
	if f.Store == nil {
		return kv.VersionedValue{}, errors.New("store not configured")
	}

	if req.Key == "" {
		return kv.VersionedValue{}, errors.New("key cannot be empty")
	}

	select {
	case <-ctx.Done():
		return kv.VersionedValue{}, ctx.Err()
	case <-time.After(f.ApplyDelay):
	}

	return f.Store.SetWithVersion(ctx, req.Key, req.Value, req.Version), nil
}

// LocalRead returns the locally stored value after respecting the read delay (used for testing windows).
func (f *Follower) LocalRead(ctx context.Context, key string) (kv.VersionedValue, bool, error) {
	if f.Store == nil {
		return kv.VersionedValue{}, false, errors.New("store not configured")
	}

	select {
	case <-ctx.Done():
		return kv.VersionedValue{}, false, ctx.Err()
	case <-time.After(f.ReadDelay):
	}

	val, ok := f.Store.Get(ctx, key)
	return val, ok, nil
}
