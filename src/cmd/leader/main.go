package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"cs6650/hw10/internal/api"
	"cs6650/hw10/internal/cluster"
	"cs6650/hw10/internal/kv"
)

// main boots the node as a leader or follower based on CLI flags and starts the HTTP server.
func main() {
	var (
		listenAddr  string
		nodeID      string
		roleRaw     string
		strategyRaw string
		peerList    string
	)

	flag.StringVar(&listenAddr, "listen", ":8080", "HTTP listen address")
	flag.StringVar(&nodeID, "id", hostnameOrDefault(), "node ID")
	flag.StringVar(&roleRaw, "role", "leader", "node role: leader or follower")
	flag.StringVar(&strategyRaw, "strategy", "strong", "replication strategy (strong|fast|quorum)")
	flag.StringVar(&peerList, "peers", "", "comma-separated list of peer base URLs")
	flag.Parse()

	role := cluster.Role(strings.ToLower(strings.TrimSpace(roleRaw)))
	if role != cluster.RoleLeader && role != cluster.RoleFollower {
		log.Fatalf("invalid role %q", roleRaw)
	}

	strategyKind, err := cluster.ParseStrategyKind(strategyRaw)
	if err != nil {
		log.Fatalf("invalid strategy: %v", err)
	}

	strategy := cluster.StrategyByKind(strategyKind)

	store := kv.NewStore()
	httpClient := &http.Client{
		Timeout: 5 * time.Second,
	}

	var leader *cluster.Leader
	var follower *cluster.Follower

	switch role {
	case cluster.RoleLeader:
		leader = &cluster.Leader{
			NodeID:                nodeID,
			Store:                 store,
			Strategy:              strategy,
			Client:                httpClient,
			WritePropagationDelay: 200 * time.Millisecond,
		}

		peers := parsePeers(peerList)
		followers := make([]cluster.Peer, 0, len(peers))
		for _, peer := range peers {
			followers = append(followers, cluster.NewHTTPPeer(peer, httpClient))
		}
		leader.Followers = followers
	case cluster.RoleFollower:
		follower = &cluster.Follower{
			NodeID:     nodeID,
			Store:      store,
			ApplyDelay: 100 * time.Millisecond,
			ReadDelay:  50 * time.Millisecond,
		}
	}

	srv := api.NewServer(role, leader, follower)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	server := &http.Server{
		Addr:        listenAddr,
		Handler:     mux,
		ReadTimeout: 15 * time.Second,
	}

	log.Printf("starting %s node %q on %s with strategy %s", role, nodeID, listenAddr, strategy.Name)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

// parsePeers splits the peers flag into individual base URLs.
func parsePeers(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// hostnameOrDefault picks a stable node ID when one is not supplied.
func hostnameOrDefault() string {
	if host, err := os.Hostname(); err == nil && host != "" {
		return host
	}

	if env := os.Getenv("NODE_ID"); env != "" {
		return env
	}

	return randomID()
}

// randomID produces a simple, time-based node identifier.
func randomID() string {
	return "node-" + time.Now().Format("150405.000")
}

// WaitForPort repeatedly tries to dial the provided address until it responds
// or the context is cancelled.
func WaitForPort(ctx context.Context, addr string) error {
	var d net.Dialer
	for {
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			conn.Close()
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
