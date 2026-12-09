package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ngdtin979/ngdtin979agent/internal/config"
	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

func TestOrchestratorDirectAnswer(t *testing.T) {
	var plannerHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != config.PlannerModel {
			t.Fatalf("expected only planner %s, got %s", config.PlannerModel, req.Model)
		}
		plannerHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"model":"claude-fable-5.2","choices":[{"message":{"content":"4"}}],"usage":{"total_tokens":42}}`)
	}))
	defer srv.Close()

	var out bytes.Buffer
	sess := NewSession(llm.NewClient(srv.URL, "sk-test", 0), t.TempDir(), &out)
	ans, err := sess.RunTurn(context.Background(), "2+2?")
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if strings.TrimSpace(ans) != "4" || plannerHits.Load() != 1 {
		t.Fatalf("unexpected answer=%q hits=%d", ans, plannerHits.Load())
	}
}

func TestOrchestratorPlanHandbackAndExecute(t *testing.T) {
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			// Planner initial plan
			_, _ = fmt.Fprint(w, `{"model":"claude-fable-5.2","choices":[{"message":{"tool_calls":[{"id":"p1","type":"function","function":{"name":"exit_plan_mode","arguments":"{\"plan\":\"1. write out.txt\"}"}}]}}]}`)
		case 2:
			// Executor hands back once
			_, _ = fmt.Fprint(w, `{"model":"gpt-6.2-astra","choices":[{"message":{"tool_calls":[{"id":"e1","type":"function","function":{"name":"hand_back_to_planner","arguments":"{\"reason\":\"confirm exact text\"}"}}]}}]}`)
		case 3:
			// Planner revises plan
			_, _ = fmt.Fprint(w, `{"model":"claude-fable-5.2","choices":[{"message":{"tool_calls":[{"id":"p2","type":"function","function":{"name":"exit_plan_mode","arguments":"{\"plan\":\"write out.txt with content verified\"}"}}]}}]}`)
		case 4:
			// Executor writes file
			_, _ = fmt.Fprint(w, `{"model":"gpt-6.2-astra","choices":[{"message":{"tool_calls":[{"id":"e2","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"out.txt\",\"content\":\"verified\"}"}}]}}]}`)
		default:
			// Executor final answer
			_, _ = fmt.Fprint(w, `{"model":"gpt-6.2-astra","choices":[{"message":{"content":"Done writing out.txt"}}]}`)
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	var out bytes.Buffer
	sess := NewSession(llm.NewClient(srv.URL, "sk-test", 0), ws, &out)
	ans, err := sess.RunTurn(context.Background(), "create out.txt")
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if !strings.Contains(ans, "Done") {
		t.Fatalf("unexpected final answer: %q", ans)
	}
	data, err := os.ReadFile(filepath.Join(ws, "out.txt"))
	if err != nil || string(data) != "verified" {
		t.Fatalf("expected out.txt='verified', got %q err=%v", string(data), err)
	}
}
