package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"cs6650/hw10/internal/cluster"
	"cs6650/hw10/internal/kv"
)

// Server provides HTTP handlers for the KV service.
type Server struct {
	Role     cluster.Role
	Leader   *cluster.Leader
	Follower *cluster.Follower
}

// NewServer constructs a new HTTP server wrapper for the given role.
func NewServer(role cluster.Role, leader *cluster.Leader, follower *cluster.Follower) *Server {
	return &Server{
		Role:     role,
		Leader:   leader,
		Follower: follower,
	}
}

// RegisterRoutes registers the HTTP handlers with the provided mux.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/set", s.handleSet)
	mux.HandleFunc("/get", s.handleGet)
	mux.HandleFunc("/local_read", s.handleLocalRead)
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/internal/replicate", s.handleReplicate)
}

type setRequest struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type setResponse struct {
	Version int64     `json:"version"`
	Updated time.Time `json:"updated"`
}

// handleSet accepts client writes, forwarding them to the leader implementation.
func (s *Server) handleSet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.Role != cluster.RoleLeader {
		http.Error(w, "writes must go to the leader", http.StatusBadRequest)
		return
	}

	if s.Leader == nil {
		http.Error(w, "leader not configured", http.StatusInternalServerError)
		return
	}

	defer r.Body.Close()

	var req setRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	entry, err := s.Leader.HandleSet(r.Context(), req.Key, req.Value)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, cluster.ErrWriteQuorum) {
			status = http.StatusServiceUnavailable
		}
		http.Error(w, err.Error(), status)
		return
	}

	writeJSON(w, http.StatusCreated, setResponse{
		Version: entry.Version,
		Updated: entry.Updated,
	})
}

// handleGet serves reads, calling either the leader quorum logic or a follower local read.
func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	key := r.URL.Query().Get("key")
	if key == "" {
		http.Error(w, "missing key parameter", http.StatusBadRequest)
		return
	}

	switch s.Role {
	case cluster.RoleLeader:
		if s.Leader == nil {
			http.Error(w, "leader not configured", http.StatusInternalServerError)
			return
		}

		entry, err := s.Leader.HandleGet(r.Context(), key)
		if errors.Is(err, cluster.ErrNotFound) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		} else if errors.Is(err, cluster.ErrReadQuorum) {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		writeJSON(w, http.StatusOK, entry)
	case cluster.RoleFollower:
		if s.Follower == nil {
			http.Error(w, "follower not configured", http.StatusInternalServerError)
			return
		}

		entry, ok, err := s.Follower.LocalRead(r.Context(), key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		writeJSON(w, http.StatusOK, entry)
	default:
		http.Error(w, "unknown role", http.StatusInternalServerError)
	}
}

// handleLocalRead exposes a raw local read for testing inconsistency windows.
func (s *Server) handleLocalRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	key := r.URL.Query().Get("key")
	if key == "" {
		http.Error(w, "missing key parameter", http.StatusBadRequest)
		return
	}

	var (
		entry kv.VersionedValue
		ok    bool
		err   error
	)

	switch s.Role {
	case cluster.RoleLeader:
		if s.Leader == nil {
			http.Error(w, "leader not configured", http.StatusInternalServerError)
			return
		}
		entry, ok = s.Leader.Store.Get(r.Context(), key)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	case cluster.RoleFollower:
		if s.Follower == nil {
			http.Error(w, "follower not configured", http.StatusInternalServerError)
			return
		}
		entry, ok, err = s.Follower.LocalRead(r.Context(), key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	default:
		http.Error(w, "unknown role", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, entry)
}

// handleHealth provides a lightweight readiness probe for ALB health checks.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// handleReplicate receives leader-to-follower replication messages.
func (s *Server) handleReplicate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.Role != cluster.RoleFollower {
		http.Error(w, "replication endpoint is for followers only", http.StatusBadRequest)
		return
	}

	if s.Follower == nil {
		http.Error(w, "follower not configured", http.StatusInternalServerError)
		return
	}

	defer r.Body.Close()

	var req cluster.ReplicationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.Key == "" {
		http.Error(w, "key cannot be empty", http.StatusBadRequest)
		return
	}

	if _, err := s.Follower.ApplyReplication(r.Context(), req); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// writeJSON writes a JSON payload with the given status and ignores encode errors.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
