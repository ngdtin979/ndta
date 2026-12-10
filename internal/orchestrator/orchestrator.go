// Package orchestrator coordinates the fixed claude-opus-5-5 Planner and claude-sonnet-5-5 Executor loop.
package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ngdtin979/ngdtin979agent/internal/config"
	"github.com/ngdtin979/ngdtin979agent/internal/contextmgr"
	"github.com/ngdtin979/ngdtin979agent/internal/llm"
	"github.com/ngdtin979/ngdtin979agent/internal/tools"
)

const (
	maxPlannerSteps  = 12
	maxExecutorSteps = 24
	maxReplans       = 3
)

// Session manages conversation history and cumulative token metrics for a workspace.
type Session struct {
	Client    *llm.Client
	Workspace string
	Out       io.Writer
	History   []llm.Message
	Locker    *tools.PathLocker
	Tracker   *tools.ChangeTracker
	Requests  int
	Tokens    int
}

// NewSession constructs a workspace-scoped Orchestrator session.
func NewSession(client *llm.Client, workspace string, out io.Writer) *Session {
	if out == nil {
		out = os.Stdout
	}
	return &Session{
		Client:    client,
		Workspace: workspace,
		Out:       out,
		Locker:    tools.NewPathLocker(),
		Tracker:   tools.NewChangeTracker(),
	}
}

// RunTurn processes a single user prompt using Planner (claude-opus-5-5) and Executor (claude-sonnet-5-5).
func (s *Session) RunTurn(ctx context.Context, userPrompt string) (string, error) {
	summary := discoverWorkspace(s.Workspace)
	plannerSys := fmt.Sprintf(plannerSystemTemplate, s.Workspace, summary)

	s.History = contextmgr.Compact(s.History, contextmgr.DefaultBudgetChars)
	plannerMsgs := make([]llm.Message, 0, len(s.History)+2)
	plannerMsgs = append(plannerMsgs, llm.Message{Role: "system", Content: plannerSys})
	plannerMsgs = append(plannerMsgs, s.History...)
	plannerMsgs = append(plannerMsgs, llm.Message{Role: "user", Content: userPrompt})

	outcome, plannerOut, plannerMsgs, err := s.runLoop(
		ctx,
		"Planner",
		config.PlannerModel,
		tools.RolePlanner,
		plannerMsgs,
		maxPlannerSteps,
		"exit_plan_mode",
	)
	if err != nil {
		return "", err
	}
	if outcome == "answer" {
		s.History = append(s.History,
			llm.Message{Role: "user", Content: userPrompt},
			llm.Message{Role: "assistant", Content: plannerOut},
		)
		return plannerOut, nil
	}

	plan := plannerOut
	var finalReply string
	for attempt := 0; attempt <= maxReplans; attempt++ {
		fmt.Fprintf(s.Out, "\n--- Plan (Planner -> Executor) ---\n%s\n----------------------------------\n", plan)

		execMsgs := make([]llm.Message, 0, len(s.History)+2)
		execMsgs = append(execMsgs, llm.Message{Role: "system", Content: fmt.Sprintf(executorSystemTemplate, s.Workspace)})
		execMsgs = append(execMsgs, s.History...)
		execMsgs = append(execMsgs, llm.Message{
			Role:    "user",
			Content: fmt.Sprintf("User request:\n%s\n\nApproved plan:\n%s", userPrompt, plan),
		})

		exOutcome, exOut, _, err := s.runLoop(
			ctx,
			"Executor",
			config.ExecutorModel,
			tools.RoleExecutor,
			execMsgs,
			maxExecutorSteps,
			"hand_back_to_planner",
		)
		if err != nil {
			return "", err
		}
		if exOutcome != "handoff" {
			finalReply = exOut
			if finalReply == "" {
				finalReply = "(Executor finished.)"
			}
			break
		}
		if attempt == maxReplans {
			finalReply = fmt.Sprintf("Stopped after %d replans. Executor handback: %s", maxReplans, exOut)
			break
		}

		plannerMsgs = append(plannerMsgs, llm.Message{
			Role: "user",
			Content: fmt.Sprintf(
				"Executor handed control back with this issue:\n%s\n\nInspect if needed and either answer directly or call exit_plan_mode with an updated plan.",
				exOut,
			),
		})
		pOutcome, pOut, updatedMsgs, err := s.runLoop(
			ctx,
			"Planner",
			config.PlannerModel,
			tools.RolePlanner,
			plannerMsgs,
			maxPlannerSteps,
			"exit_plan_mode",
		)
		if err != nil {
			return "", err
		}
		plannerMsgs = updatedMsgs
		if pOutcome == "answer" {
			finalReply = pOut
			break
		}
		plan = pOut
	}

	s.History = append(s.History,
		llm.Message{Role: "user", Content: userPrompt},
		llm.Message{Role: "assistant", Content: finalReply},
	)
	return finalReply, nil
}

func (s *Session) runLoop(
	ctx context.Context,
	label string,
	model string,
	role tools.Role,
	messages []llm.Message,
	maxSteps int,
	stopTool string,
) (string, string, []llm.Message, error) {
	defs := tools.DefsForRole(role)
	allowed := tools.AllowedSet(defs)
	env := tools.Env{
		Workspace: s.Workspace,
		Locker:    s.Locker,
		Tracker:   s.Tracker,
	}

	fmt.Fprintf(s.Out, "\n[%s: %s]\n", label, model)
	lastText := ""

	for step := 0; step < maxSteps; step++ {
		messages = contextmgr.Compact(messages, contextmgr.DefaultBudgetChars)
		streamed := false
		req := llm.ChatRequest{
			Model:       model,
			Messages:    messages,
			Tools:       defs,
			Temperature: 0.2,
			MaxTokens:   4096,
			OnText: func(chunk string) {
				streamed = true
				_, _ = fmt.Fprint(s.Out, chunk)
			},
		}
		var resp llm.Response
		var err error
		if role == tools.RolePlanner {
			resp, _, err = s.Client.ChatWithFallback(ctx, model, config.ExecutorModel, req, func(fErr error) {
				_, _ = fmt.Fprintf(s.Out, "\n[Fallback: %s unavailable (%v) -> using %s]\n", model, fErr, config.ExecutorModel)
			})
		} else {
			resp, err = s.Client.Chat(ctx, req)
		}
		if err != nil {
			return "", "", messages, err
		}
		s.Requests++
		if resp.Usage != nil {
			s.Tokens += resp.Usage.TotalTokens
		}
		if streamed {
			_, _ = fmt.Fprintln(s.Out)
		}

		content := resp.Content
		calls := resp.ToolCalls
		if len(calls) == 0 && content != "" {
			content, calls = llm.ParseFallbackToolCalls(content)
		}
		if content != "" {
			lastText = content
		}

		if len(calls) == 0 {
			messages = append(messages, llm.Message{Role: "assistant", Content: content})
			return "answer", content, messages, nil
		}

		var assistantContent any
		if content != "" {
			assistantContent = content
		}
		messages = append(messages, llm.Message{
			Role:      "assistant",
			Content:   assistantContent,
			ToolCalls: calls,
		})

		for _, tc := range calls {
			if tc.Function.Name == stopTool {
				key := "plan"
				if stopTool == "hand_back_to_planner" {
					key = "reason"
				}
				handoffText := extractStringField(tc.Function.Arguments, key)
				messages = append(messages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Content:    "Handoff accepted.",
				})
				return "handoff", handoffText, messages, nil
			}

			fmt.Fprintf(s.Out, "  -> [Tool: %s(%s)]\n", tc.Function.Name, truncateInline(tc.Function.Arguments, 72))
			result := tools.Execute(ctx, env, allowed, tc.Function.Name, tc.Function.Arguments)
			firstLine := strings.SplitN(result, "\n", 2)[0]
			fmt.Fprintf(s.Out, "     %s\n", truncateInline(firstLine, 110))

			messages = append(messages, llm.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    result,
			})
		}
	}

	return "max_steps", lastText, messages, nil
}

func extractStringField(rawJSON, key string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &m); err == nil {
		if v, ok := m[key]; ok && v != nil {
			return fmt.Sprint(v)
		}
	}
	return rawJSON
}

func truncateInline(s string, maxLen int) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
