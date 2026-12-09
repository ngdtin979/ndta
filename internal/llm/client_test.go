package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
