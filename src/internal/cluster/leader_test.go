package cluster_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"cs6650/hw10/internal/api"
	"cs6650/hw10/internal/cluster"
	"cs6650/hw10/internal/kv"
)

func TestLeaderStrongConsistencyRead(t *testing.T) {
	tc := startTestCluster(t, cluster.StrategyByKind(cluster.StrategyStrongConsistency), 4,
		50*time.Millisecond, 25*time.Millisecond, 10*time.Millisecond)
	defer tc.Close()

	const (
		key   = "alpha"
		value = "value-strong"
	)

	postSet(t, tc.LeaderServer.URL, key, value)

	leaderValue, ok := getValue(t, tc.LeaderServer.URL, key)
	if !ok {
		t.Fatalf("leader missing value for key %q", key)
	}
	if leaderValue.Value != value {
		t.Fatalf("leader returned %q, expected %q", leaderValue.Value, value)
	}

	followerValue, ok := getValue(t, tc.FollowerServers[0].URL, key)
	if !ok {
		t.Fatalf("follower missing value for key %q", key)
	}
	if followerValue.Value != value {
		t.Fatalf("follower returned %q, expected %q", followerValue.Value, value)
	}
}

func TestLeaderLocalReadExposesStaleness(t *testing.T) {
	tc := startTestCluster(t, cluster.StrategyByKind(cluster.StrategyStrongConsistency), 4,
		50*time.Millisecond, 300*time.Millisecond, 50*time.Millisecond)
	defer tc.Close()

	const (
		key        = "doc"
		initialVal = "v1"
		updatedVal = "v2"
	)

	initialSet := postSet(t, tc.LeaderServer.URL, key, initialVal)

	// Ensure followers are caught up with the initial value.
	followerValue, ok := getValue(t, tc.FollowerServers[0].URL, key)
	if !ok || followerValue.Value != initialVal {
		t.Fatalf("expected follower to have initial value %q, got %+v (ok=%v)", initialVal, followerValue, ok)
	}

	// Switch to the fast-write strategy (W=1).
	tc.LeaderLogic.Strategy = cluster.StrategyByKind(cluster.StrategyFastWrite)

	postSet(t, tc.LeaderServer.URL, key, updatedVal)

	// Immediately read the follower's local state; replication should not have applied yet.
	localValue, ok := localRead(t, tc.FollowerServers[0].URL, key)
	if !ok {
		t.Fatalf("expected local read to return a value")
	}
	if localValue.Value != initialVal {
		t.Fatalf("expected stale value %q, got %q", initialVal, localValue.Value)
	}
	if localValue.Version != initialSet.Version {
		t.Fatalf("expected stale version %d, got %d", initialSet.Version, localValue.Version)
	}

	// Eventually the follower should observe the updated value.
	time.Sleep(400 * time.Millisecond)

	finalValue, ok := getValue(t, tc.FollowerServers[0].URL, key)
	if !ok {
		t.Fatalf("expected follower to have propagated value for key %q", key)
	}
	if finalValue.Value != updatedVal {
		t.Fatalf("expected propagated value %q, got %q", updatedVal, finalValue.Value)
	}
	if finalValue.Version <= localValue.Version {
		t.Fatalf("expected newer version than %d, got %d", localValue.Version, finalValue.Version)
	}
}

func TestLeaderReadQuorumReturnsLatestVersion(t *testing.T) {
	tc := startTestCluster(t, cluster.StrategyByKind(cluster.StrategyStrongConsistency), 4,
		50*time.Millisecond, 300*time.Millisecond, 50*time.Millisecond)
	defer tc.Close()

	const key = "item"

	postSet(t, tc.LeaderServer.URL, key, "initial")

	tc.LeaderLogic.Strategy = cluster.StrategyByKind(cluster.StrategyFastWrite)

	postSet(t, tc.LeaderServer.URL, key, "updated")

	value, ok := getValue(t, tc.LeaderServer.URL, key)
	if !ok {
		t.Fatalf("leader read returned not found")
	}
	if value.Value != "updated" {
		t.Fatalf("expected leader read to return latest value 'updated', got %q", value.Value)
	}
}

// testCluster bundles together a leader and follower HTTP servers for integration-style testing.
type testCluster struct {
	LeaderServer    *httptest.Server
	FollowerServers []*httptest.Server
	LeaderLogic     *cluster.Leader
}

func (tc *testCluster) Close() {
	if tc.LeaderServer != nil {
		tc.LeaderServer.Close()
	}
	for _, srv := range tc.FollowerServers {
		srv.Close()
	}
}

func startTestCluster(t *testing.T, strategy cluster.Strategy, followerCount int, writeDelay, applyDelay, readDelay time.Duration) *testCluster {
	t.Helper()

	httpClient := &http.Client{Timeout: 3 * time.Second}
	followerServers := make([]*httptest.Server, 0, followerCount)
	followerPeers := make([]cluster.Peer, 0, followerCount)

	for i := 0; i < followerCount; i++ {
		store := kv.NewStore()
		follower := &cluster.Follower{
			NodeID:     fmt.Sprintf("follower-%d", i),
			Store:      store,
			ApplyDelay: applyDelay,
			ReadDelay:  readDelay,
		}

		mux := http.NewServeMux()
		api.NewServer(cluster.RoleFollower, nil, follower).RegisterRoutes(mux)
		server := httptest.NewServer(mux)
		followerServers = append(followerServers, server)
		followerPeers = append(followerPeers, cluster.NewHTTPPeer(server.URL, httpClient))
	}

	leaderStore := kv.NewStore()
	leader := &cluster.Leader{
		NodeID:                "leader",
		Store:                 leaderStore,
		Strategy:              strategy,
		Followers:             followerPeers,
		WritePropagationDelay: writeDelay,
	}

	mux := http.NewServeMux()
	api.NewServer(cluster.RoleLeader, leader, nil).RegisterRoutes(mux)
	leaderServer := httptest.NewServer(mux)

	return &testCluster{
		LeaderServer:    leaderServer,
		FollowerServers: followerServers,
		LeaderLogic:     leader,
	}
}

type setResponse struct {
	Version int64     `json:"version"`
	Updated time.Time `json:"updated"`
}

type valueResponse struct {
	Value   string    `json:"value"`
	Version int64     `json:"version"`
	Updated time.Time `json:"updated"`
}

func postSet(t *testing.T, baseURL, key, value string) setResponse {
	t.Helper()

	payload := map[string]string{
		"key":   key,
		"value": value,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal set payload: %v", err)
	}

	resp, err := http.Post(baseURL+"/set", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("set request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("set expected 201, got %d", resp.StatusCode)
	}

	var res setResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode set response: %v", err)
	}
	return res
}

func getValue(t *testing.T, baseURL, key string) (valueResponse, bool) {
	t.Helper()

	resp, err := http.Get(baseURL + "/get?key=" + url.QueryEscape(key))
	if err != nil {
		t.Fatalf("get request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return valueResponse{}, false
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get expected 200, got %d", resp.StatusCode)
	}

	var res valueResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode get response: %v", err)
	}
	return res, true
}

func localRead(t *testing.T, baseURL, key string) (valueResponse, bool) {
	t.Helper()

	resp, err := http.Get(baseURL + "/local_read?key=" + url.QueryEscape(key))
	if err != nil {
		t.Fatalf("local_read request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return valueResponse{}, false
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("local_read expected 200, got %d", resp.StatusCode)
	}

	var res valueResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode local_read response: %v", err)
	}
	return res, true
}
