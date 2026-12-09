package swarm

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
	"sync"
	"testing"

	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

func TestSwarmDAGBoardAndVerifier(t *testing.T) {
	var mu sync.Mutex
	var order []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string        `json:"model"`
			Messages []llm.Message `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		sys := fmt.Sprint(req.Messages[0].Content)

		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(sys, "Swarm Coordinator"):
			tasksJSON := `[{"id":"t1","worker":"w1","title":"write a","instructions":"create a.txt"},` +
				`{"id":"t2","worker":"w2","title":"write b","instructions":"create b.txt"},` +
				`{"id":"t3","worker":"w3","title":"merge","depends_on":["t1","t2"],"instructions":"create c.txt"}]`
			argBytes, _ := json.Marshal(map[string]string{
				"goal":       "build a and b then verify",
				"tasks_json": tasksJSON,
			})
			resp := map[string]any{
				"model": req.Model,
				"choices": []any{map[string]any{
					"message": map[string]any{
						"tool_calls": []any{map[string]any{
							"id": "coord_1", "type": "function",
							"function": map[string]any{"name": "spawn_swarm", "arguments": string(argBytes)},
						}},
					},
				}},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case strings.Contains(sys, `Worker "w1"`), strings.Contains(sys, `Worker "w2"`), strings.Contains(sys, `Worker "w3"`):
			if len(req.Messages) == 2 {
				var path, content, workerID string
				switch {
				case strings.Contains(sys, `Worker "w1"`):
					path, content, workerID = "a.txt", "alpha", "w1"
				case strings.Contains(sys, `Worker "w2"`):
					path, content, workerID = "b.txt", "beta", "w2"
				default:
					path, content, workerID = "c.txt", "gamma", "w3"
				}
				mu.Lock()
				order = append(order, workerID)
				mu.Unlock()
				args := fmt.Sprintf(`{"path":%q,"content":%q}`, path, content)
				resp := map[string]any{
					"model": req.Model,
					"choices": []any{map[string]any{
						"message": map[string]any{
							"tool_calls": []any{map[string]any{
								"id": "w_write", "type": "function",
								"function": map[string]any{"name": "write_file", "arguments": args},
							}},
						},
					}},
				}
				_ = json.NewEncoder(w).Encode(resp)
			} else {
				resp := map[string]any{
					"model": req.Model,
					"choices": []any{map[string]any{
						"message": map[string]any{
							"tool_calls": []any{map[string]any{
								"id": "w_done", "type": "function",
								"function": map[string]any{"name": "finish_task", "arguments": `{"summary":"ok","files_changed":"a.txt, b.txt"}`},
							}},
						},
					}},
				}
				_ = json.NewEncoder(w).Encode(resp)
			}

		case strings.Contains(sys, "Swarm Verifier"):
			resp := map[string]any{
				"model": req.Model,
				"choices": []any{map[string]any{
					"message": map[string]any{
						"tool_calls": []any{map[string]any{
							"id": "v_1", "type": "function",
							"function": map[string]any{"name": "approve_swarm", "arguments": `{"summary":"all verified"}`},
						}},
					},
				}},
			}
			_ = json.NewEncoder(w).Encode(resp)
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	var out bytes.Buffer
	eng := NewEngine(llm.NewClient(srv.URL, "sk-test", 0), ws, &out)
	st, err := eng.Run(context.Background(), "build a and b then c")
	if err != nil {
		t.Fatalf("Swarm Run failed: %v", err)
	}
	if st.Status != RunCompleted {
		t.Fatalf("expected completed, got %s (%s)", st.Status, st.Summary)
	}
	if len(order) != 3 || order[2] != "w3" {
		t.Fatalf("expected w3 after w1/w2 dependency, got order %v", order)
	}
	for _, fname := range []string{"a.txt", "b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(ws, fname)); err != nil {
			t.Fatalf("missing output %s: %v", fname, err)
		}
	}
	loaded, err := LoadLatest(ws)
	if err != nil || loaded.RunID != st.RunID || len(loaded.Board) == 0 {
		t.Fatalf("LoadLatest mismatch: %+v err=%v", loaded, err)
	}
}
