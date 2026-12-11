// Package contextmgr tracks message byte/token budgets and compacts older history.
package contextmgr

import (
	"fmt"
	"strings"

	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

const (
	// DefaultBudgetChars triggers automatic compaction of the request copy while the full thread remains persisted.
	DefaultBudgetChars = 180000
	maxOldToolChars    = 2000
)

// EstimateChars approximates total payload size across messages.
func EstimateChars(msgs []llm.Message) int {
	total := 0
	for _, m := range msgs {
		total += len(msgText(m.Content))
		for _, tc := range m.ToolCalls {
			total += len(tc.Function.Name) + len(tc.Function.Arguments)
		}
	}
	return total
}

// Compact trims oversized old tool outputs and drops stale middle turns if needed,
// preserving system messages and the most recent tail turns intact.
func Compact(msgs []llm.Message, budgetChars int) []llm.Message {
	if budgetChars <= 0 {
		return msgs
	}
	if EstimateChars(msgs) <= budgetChars || len(msgs) <= 4 {
		return msgs
	}

	out := make([]llm.Message, len(msgs))
	copy(out, msgs)

	// Pass 1: truncate oversized old tool outputs outside the last 4 messages.
	tailStart := len(out) - 4
	for i := 0; i < tailStart; i++ {
		if out[i].Role == "tool" {
			text := msgText(out[i].Content)
			if len(text) > maxOldToolChars {
				out[i].Content = text[:maxOldToolChars] + "\n... [compacted earlier tool output]"
			}
		}
	}
	if EstimateChars(out) <= budgetChars {
		return out
	}

	// Pass 2: retain leading system prompt(s), insert a compact marker, and keep recent user/assistant slice.
	sysEnd := 0
	for sysEnd < len(out) && out[sysEnd].Role == "system" {
		sysEnd++
	}

	keepFrom := len(out) - 6
	if keepFrom <= sysEnd {
		return out
	}
	// Advance keepFrom forward so we do not orphan a 'tool' message without its assistant tool_call.
	for keepFrom < len(out)-1 && out[keepFrom].Role != "user" {
		keepFrom++
	}
	if keepFrom <= sysEnd || keepFrom >= len(out) {
		return out
	}

	dropped := keepFrom - sysEnd
	marker := llm.Message{
		Role:    "system",
		Content: fmt.Sprintf("[Context compacted: %d earlier messages omitted to preserve token budget.]", dropped),
	}

	compacted := make([]llm.Message, 0, sysEnd+1+(len(out)-keepFrom))
	compacted = append(compacted, out[:sysEnd]...)
	compacted = append(compacted, marker)
	compacted = append(compacted, out[keepFrom:]...)
	return compacted
}

func msgText(content any) string {
	if content == nil {
		return ""
	}
	if s, ok := content.(string); ok {
		return s
	}
	return strings.TrimSpace(fmt.Sprint(content))
}
