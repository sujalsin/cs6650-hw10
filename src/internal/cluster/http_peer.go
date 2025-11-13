package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"cs6650/hw10/internal/kv"
)

// NewHTTPPeer returns a Peer implementation backed by HTTP endpoints.
func NewHTTPPeer(base string, client *http.Client) Peer {
	if client == nil {
		client = http.DefaultClient
	}

	return &httpPeer{
		id:     base,
		base:   strings.TrimRight(base, "/"),
		client: client,
	}
}

type httpPeer struct {
	id     string
	base   string
	client *http.Client
}

func (p *httpPeer) ID() string {
	return p.id
}

// Replicate sends a replication payload to the follower over HTTP.
func (p *httpPeer) Replicate(ctx context.Context, req ReplicationRequest) error {
	u := p.resolve("/internal/replicate")

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal replicate request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("prepare replicate request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("replicate request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("replicate failed: %s", resp.Status)
	}

	return nil
}

// LocalRead calls the follower's /local_read endpoint for diagnostic reads.
func (p *httpPeer) LocalRead(ctx context.Context, key string) (kv.VersionedValue, error) {
	u := p.resolveWithQuery("/local_read", key)
	return p.getValue(ctx, u)
}

// Get calls the follower's /get endpoint and returns the decoded value.
func (p *httpPeer) Get(ctx context.Context, key string) (kv.VersionedValue, error) {
	u := p.resolveWithQuery("/get", key)
	return p.getValue(ctx, u)
}

// getValue performs the shared GET logic used by LocalRead and Get.
func (p *httpPeer) getValue(ctx context.Context, endpoint string) (kv.VersionedValue, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return kv.VersionedValue{}, fmt.Errorf("prepare get request: %w", err)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return kv.VersionedValue{}, fmt.Errorf("get request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return kv.VersionedValue{}, ErrNotFound
	}

	if resp.StatusCode >= 400 {
		return kv.VersionedValue{}, fmt.Errorf("get failed: %s", resp.Status)
	}

	var val kv.VersionedValue
	if err := json.NewDecoder(resp.Body).Decode(&val); err != nil {
		return kv.VersionedValue{}, fmt.Errorf("decode response: %w", err)
	}

	return val, nil
}

func (p *httpPeer) resolve(endpoint string) string {
	if strings.HasPrefix(endpoint, "/") {
		endpoint = endpoint[1:]
	}

	u, err := url.Parse(p.base)
	if err != nil {
		return p.base + "/" + endpoint
	}

	u.Path = path.Join(u.Path, endpoint)
	return u.String()
}

func (p *httpPeer) resolveWithQuery(endpoint, key string) string {
	u, err := url.Parse(p.resolve(endpoint))
	if err != nil {
		return p.resolve(endpoint) + "?key=" + url.QueryEscape(key)
	}

	q := u.Query()
	q.Set("key", key)
	u.RawQuery = q.Encode()
	return u.String()
}

// WithTimeout returns a new context with a default timeout for peer requests.
func WithTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, d)
}
