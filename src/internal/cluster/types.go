package cluster

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNotFound indicates a key was not found in the store.
var ErrNotFound = errors.New("key not found")

// ErrWriteQuorum indicates that a write quorum could not be achieved.
var ErrWriteQuorum = errors.New("write quorum not satisfied")

// ErrReadQuorum indicates that a read quorum could not be achieved.
var ErrReadQuorum = errors.New("read quorum not satisfied")

// Role describes the role a node plays in the cluster.
type Role string

const (
	// RoleLeader indicates the node is acting as the leader.
	RoleLeader Role = "leader"
	// RoleFollower indicates the node is acting as a follower.
	RoleFollower Role = "follower"
)

// StrategyKind identifies a named replication strategy.
type StrategyKind string

const (
	StrategyStrongConsistency StrategyKind = "strong" // W=5, R=1
	StrategyFastWrite         StrategyKind = "fast"   // W=1, R=5
	StrategyQuorum            StrategyKind = "quorum" // W=3, R=3
)

// Strategy defines quorum parameters for reads and writes.
type Strategy struct {
	Name string
	R    int
	W    int
}

// ParseStrategyKind converts user input into a StrategyKind.
func ParseStrategyKind(raw string) (StrategyKind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "strong", "w5r1":
		return StrategyStrongConsistency, nil
	case "fast", "w1r5":
		return StrategyFastWrite, nil
	case "quorum", "w3r3":
		return StrategyQuorum, nil
	default:
		return "", fmt.Errorf("unknown strategy %q", raw)
	}
}

// StrategyByKind returns the Strategy definition for a given kind.
func StrategyByKind(kind StrategyKind) Strategy {
	switch kind {
	case StrategyStrongConsistency:
		return Strategy{Name: "W=5,R=1", R: 1, W: 5}
	case StrategyFastWrite:
		return Strategy{Name: "W=1,R=5", R: 5, W: 1}
	case StrategyQuorum:
		return Strategy{Name: "W=3,R=3", R: 3, W: 3}
	default:
		return Strategy{Name: "unknown", R: 0, W: 0}
	}
}
