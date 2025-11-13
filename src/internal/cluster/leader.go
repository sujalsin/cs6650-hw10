package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"cs6650/hw10/internal/kv"
)

// Leader coordinates write requests and replication to followers.
type Leader struct {
	NodeID    string
	Strategy  Strategy
	Store     *kv.Store
	Client    *http.Client
	Followers []Peer

	WritePropagationDelay time.Duration
}

// Peer represents a follower node that can accept replication messages.
type Peer interface {
	ID() string
	Replicate(ctx context.Context, req ReplicationRequest) error
	LocalRead(ctx context.Context, key string) (kv.VersionedValue, error)
	Get(ctx context.Context, key string) (kv.VersionedValue, error)
}

// ReplicationRequest carries a versioned key-value pair for replication.
type ReplicationRequest struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Version int64  `json:"version"`
}

// HandleSet processes a client write request and replicates it according to the strategy.
func (l *Leader) HandleSet(ctx context.Context, key, value string) (kv.VersionedValue, error) {
	if key == "" {
		return kv.VersionedValue{}, errors.New("key cannot be empty")
	}

	if l.Store == nil {
		return kv.VersionedValue{}, errors.New("store not configured")
	}

	entry := l.Store.Set(ctx, key, value)

	totalNodes := 1 + len(l.Followers)
	if totalNodes == 0 {
		return kv.VersionedValue{}, errors.New("no nodes available for replication")
	}

	requiredWrites := l.Strategy.W
	if requiredWrites <= 0 {
		requiredWrites = 1
	}

	if requiredWrites > totalNodes {
		return kv.VersionedValue{}, fmt.Errorf("%w: quorum %d cannot be satisfied with %d nodes", ErrWriteQuorum, requiredWrites, totalNodes)
	}

	// Leader's own write counts as one acknowledgement.
	if requiredWrites == 1 || len(l.Followers) == 0 {
		// Fire-and-forget replication to followers in the background.
		go l.replicateAsync(key, entry, l.Followers)
		return entry, nil
	}

	successes := 1
	var errs []error

	for idx, follower := range l.Followers {
		if follower == nil {
			continue
		}

		replicationErr := l.sendReplication(ctx, follower, key, entry)
		if replicationErr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", follower.ID(), replicationErr))
		} else {
			successes++
		}

		// Sleep after each replication message to simulate storage delay.
		if delay := l.WritePropagationDelay; delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return kv.VersionedValue{}, ctx.Err()
			case <-timer.C:
			}
		}

		if successes >= requiredWrites {
			// Continue replicating to remaining followers asynchronously.
			if idx+1 < len(l.Followers) {
				remaining := append([]Peer(nil), l.Followers[idx+1:]...)
				go l.replicateAsync(key, entry, remaining)
			}
			return entry, nil
		}
	}

	if successes < requiredWrites {
		return kv.VersionedValue{}, fmt.Errorf("%w (%d/%d): %v", ErrWriteQuorum, successes, requiredWrites, errs)
	}

	return entry, nil
}

// HandleGet processes a client read request according to the configured strategy.
func (l *Leader) HandleGet(ctx context.Context, key string) (kv.VersionedValue, error) {
	if key == "" {
		return kv.VersionedValue{}, errors.New("key cannot be empty")
	}

	if l.Store == nil {
		return kv.VersionedValue{}, errors.New("store not configured")
	}

	requiredReads := l.Strategy.R
	if requiredReads <= 1 {
		val, ok := l.Store.Get(ctx, key)
		if !ok {
			return kv.VersionedValue{}, ErrNotFound
		}
		return val, nil
	}

	totalNodes := 1 + len(l.Followers)
	if requiredReads > totalNodes {
		return kv.VersionedValue{}, fmt.Errorf("%w: quorum %d cannot be satisfied with %d nodes", ErrReadQuorum, requiredReads, totalNodes)
	}

	localVal, localOK := l.Store.Get(ctx, key)
	values := make([]kv.VersionedValue, 0, totalNodes)
	responses := 0
	staleCount := 0
	var errs []error

	// Leader response counts as one response even if the key is missing locally.
	responses++
	if localOK {
		values = append(values, localVal)
	}

	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		val kv.VersionedValue
		err error
	}

	resultCh := make(chan result, len(l.Followers))

	expectedResults := 0
	for _, follower := range l.Followers {
		if follower == nil {
			continue
		}

		expectedResults++

		go func(p Peer) {
			reqCtx, reqCancel := context.WithTimeout(readCtx, 5*time.Second)
			defer reqCancel()

			val, err := p.Get(reqCtx, key)
			resultCh <- result{val: val, err: err}
		}(follower)
	}

	for i := 0; i < expectedResults; i++ {
		select {
		case <-ctx.Done():
			return kv.VersionedValue{}, ctx.Err()
		case res := <-resultCh:
			if res.err == nil {
				values = append(values, res.val)
				responses++
			} else if errors.Is(res.err, ErrNotFound) {
				responses++
				staleCount++
			} else {
				errs = append(errs, res.err)
			}
		}
	}

	if responses < requiredReads {
		return kv.VersionedValue{}, fmt.Errorf("%w (%d/%d): %v", ErrReadQuorum, responses, requiredReads, errs)
	}

	if len(values) == 0 {
		// All nodes responded but none have the value yet.
		return kv.VersionedValue{}, ErrNotFound
	}

	latest := values[0]
	for _, candidate := range values[1:] {
		if candidate.Version > latest.Version {
			latest = candidate
		} else if candidate.Version == latest.Version && candidate.Updated.After(latest.Updated) {
			latest = candidate
		}
	}

	// Attach information about stale nodes via Updated timestamp jitter (already captured).
	_ = staleCount // placeholder for potential metrics hooks

	return latest, nil
}

// sendReplication pushes one versioned update to a single follower and respects a timeout.
func (l *Leader) sendReplication(ctx context.Context, follower Peer, key string, entry kv.VersionedValue) error {
	if follower == nil {
		return errors.New("nil follower")
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return follower.Replicate(reqCtx, ReplicationRequest{
		Key:     key,
		Value:   entry.Value,
		Version: entry.Version,
	})
}

// replicateAsync continues replication in the background once the write quorum is satisfied.
func (l *Leader) replicateAsync(key string, entry kv.VersionedValue, followers []Peer) {
	if len(followers) == 0 {
		return
	}

	for _, follower := range followers {
		if follower == nil {
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := follower.Replicate(ctx, ReplicationRequest{
			Key:     key,
			Value:   entry.Value,
			Version: entry.Version,
		})
		cancel()

		if err != nil {
			continue
		}

		if delay := l.WritePropagationDelay; delay > 0 {
			time.Sleep(delay)
		}
	}
}
