package contextmgr

import (
	"strings"
	"testing"

	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

func TestCompactPreservesSystemAndRecentTurns(t *testing.T) {
	bigToolOut := strings.Repeat("x", 3000)
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "old task 1"},
		{Role: "assistant", Content: "", ToolCalls: []llm.ToolCall{{ID: "1", Type: "function", Function: llm.ToolFunction{Name: "read_file", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "1", Content: bigToolOut},
		{Role: "assistant", Content: "old answer 1"},
		{Role: "user", Content: "old task 2 " + strings.Repeat("y", 1000)},
		{Role: "assistant", Content: "old answer 2 " + strings.Repeat("z", 1000)},
		{Role: "user", Content: "latest question"},
		{Role: "assistant", Content: "latest reply"},
	}

	compacted := Compact(msgs, 1500)
	if len(compacted) >= len(msgs) {
		t.Fatalf("expected compacted length < %d, got %d", len(msgs), len(compacted))
	}
	if compacted[0].Role != "system" || compacted[0].Content != "sys" {
		t.Fatalf("lost system prompt: %+v", compacted[0])
	}
	last := compacted[len(compacted)-1]
	if last.Content != "latest reply" {
		t.Fatalf("lost latest message: %+v", last)
	}
}
