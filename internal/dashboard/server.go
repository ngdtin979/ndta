// Package dashboard provides an embedded Mission Control web server and live ANSI terminal HUD.
package dashboard

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/swarm"
)

//go:embed web/index.html
var indexHTML []byte

// Server exposes a local web dashboard and SSE stream for Swarm telemetry.
type Server struct {
	engine *swarm.Engine

	mu  sync.Mutex
	srv *http.Server
	url string
}

// NewServer creates a dashboard HTTP server bound to the given Swarm engine.
func NewServer(engine *swarm.Engine) *Server {
	return &Server{engine: engine}
}

// Start launches the localhost web dashboard if not already running and returns its URL.
func (s *Server) Start() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		return s.url, nil
	}

	ln, err := net.Listen("tcp", "127.0.0.1:7979")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/events", s.handleEvents)

	s.url = "http://" + ln.Addr().String()
	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s.url, nil
}

// Stop gracefully closes the web dashboard server.
func (s *Server) Stop(ctx context.Context) {
	s.mu.Lock()
	srv := s.srv
	s.srv = nil
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Shutdown(ctx)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexHTML)
}

func (s *Server) snapshotJSON() []byte {
	st, err := s.engine.CurrentSnapshot()
	if err != nil {
		return []byte(`{"empty":true}`)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return []byte(`{"empty":true}`)
	}
	return b
}

func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(s.snapshotJSON())
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	sendSnapshot := func() {
		_, _ = fmt.Fprintf(w, "event: state\ndata: %s\n\n", s.snapshotJSON())
		flusher.Flush()
	}

	var activeStore *swarm.Store
	var sub <-chan struct{}
	var unsub func()
	defer func() {
		if unsub != nil {
			unsub()
		}
	}()

	syncSub := func() {
		cur := s.engine.ActiveStore()
		if cur == activeStore {
			return
		}
		if unsub != nil {
			unsub()
			unsub = nil
		}
		activeStore = cur
		sub = nil
		if activeStore != nil {
			sub, unsub = activeStore.Subscribe()
		}
	}

	syncSub()
	sendSnapshot()

	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case _, ok := <-sub:
			if !ok {
				sub = nil
			}
			sendSnapshot()
		case <-ticker.C:
			syncSub()
			sendSnapshot()
		}
	}
}

// IsErrClosed reports whether an HTTP server stopped normally.
func IsErrClosed(err error) bool {
	return errors.Is(err, http.ErrServerClosed)
}
