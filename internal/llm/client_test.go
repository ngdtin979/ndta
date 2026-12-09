package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientSSEWithPingToolCallsAndRetry(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, "upstream busy")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			": ping\n\n",
			"data: {\"model\":\"gpt-6.2-astra\",\"choices\":[{\"delta\":{\"content\":\"Hi \",\"tool_calls\":[{\"index\":0,\"id\":\"call_abc\",\"type\":\"function\",\"function\":{\"name\":\"read_\",\"arguments\":\"{\\\"path\\\":\"}}]}}]}\n\n",
			": ping\n\n",
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"name\":\"file\",\"arguments\":\"\\\"a.txt\\\"}\"}}]}}]}\n\n",
			"data: {\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":20,\"total_tokens\":120}}\n\n",
			"data: [DONE]\n\n",
		}
		for _, ch := range chunks {
			_, _ = fmt.Fprint(w, ch)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "sk-test", 0)
	c.SetWallTimeout(10 * time.Second)

	var streamed string
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:    "gpt-6.2-astra",
		Messages: []Message{{Role: "user", Content: "test"}},
		OnText:   func(s string) { streamed += s },
	})
	if err != nil {
		t.Fatalf("Chat failed: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts.Load())
	}
	if resp.Content != "Hi " || streamed != "Hi " {
		t.Fatalf("unexpected content %q / streamed %q", resp.Content, streamed)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Function.Name != "read_file" || resp.ToolCalls[0].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage == nil || resp.Usage.TotalTokens != 120 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}

func TestClientAntiBotStopsImmediately(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, "Just a moment...")
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "sk-test", 0)
	_, err := c.Chat(context.Background(), ChatRequest{
		Model:    "claude-fable-5.2",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if !errors.Is(err, ErrAntiBot) {
		t.Fatalf("expected ErrAntiBot, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected no retries on anti-bot, got %d hits", hits.Load())
	}
}

func TestClientFirstDataTimeoutAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model == "claude-fable-5.2" {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			for i := 0; i < 6; i++ {
				_, _ = fmt.Fprint(w, ": ping\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(80 * time.Millisecond):
				}
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"model":"gpt-6.2-astra","choices":[{"message":{"content":"FALLBACK_OK"}}]}`)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "sk-test", 0)
	c.SetWallTimeout(5 * time.Second)
	c.SetFirstDataTimeout(150 * time.Millisecond)

	var fallbackErr error
	resp, used, err := c.ChatWithFallback(
		context.Background(),
		"claude-fable-5.2",
		"gpt-6.2-astra",
		ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}},
		func(err error) { fallbackErr = err },
	)
	if err != nil {
		t.Fatalf("ChatWithFallback failed: %v", err)
	}
	if fallbackErr == nil || !strings.Contains(fallbackErr.Error(), "keepalives") {
		t.Fatalf("expected keepalive timeout fallback error, got %v", fallbackErr)
	}
	if used != "gpt-6.2-astra" || resp.Content != "FALLBACK_OK" {
		t.Fatalf("unexpected fallback result: used=%q content=%q", used, resp.Content)
	}
}
