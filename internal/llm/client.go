package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrAntiBot indicates an upstream CAPTCHA or anti-bot challenge.
	ErrAntiBot = errors.New("endpoint returned a CAPTCHA or anti-bot challenge")

	antiBotMarkers = []string{
		"just a moment",
		"cf-turnstile",
		"g-recaptcha",
		"hcaptcha",
		"verify you are human",
	}

	fallbackToolCallRe = regexp.MustCompile(`(?s)<tool_call>\s*(\{.*?\})\s*</tool_call>`)
	fallbackFnCallsRe  = regexp.MustCompile(`(?s)<function_calls>(.*?)</function_calls>`)
	fallbackInvokeRe   = regexp.MustCompile(`(?s)<invoke\s+([^>]+)>(.*?)</invoke>`)
	fallbackParamRe    = regexp.MustCompile(`(?s)<parameter\s+([^>]+)>(.*?)</parameter>`)
	xmlAttrNameRe      = regexp.MustCompile(`name="([^"]+)"`)
)

// ToolFunction describes a function call invocation.
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolCall represents an OpenAI tool call entry.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// Message represents a chat message in OpenAI format.
type Message struct {
	Role       string     `json:"role"`
	Content    any        `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// FunctionDef defines a tool function schema.
type FunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// ToolDef wraps a FunctionDef for the OpenAI tools parameter.
type ToolDef struct {
	Type     string      `json:"type"`
	Function FunctionDef `json:"function"`
}

// Usage captures token accounting returned by the endpoint.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatRequest configures a completion call.
type ChatRequest struct {
	Model       string
	Messages    []Message
	Tools       []ToolDef
	Temperature float64
	MaxTokens   int
	OnText      func(string)
	OnReasoning func(string)
}

// Response holds the normalized completion result.
type Response struct {
	Content   string
	Reasoning string
	ToolCalls []ToolCall
	Usage     *Usage
	Model     string
	Latency   time.Duration
}

// Client communicates with an OpenAI-compatible chat completions endpoint.
type Client struct {
	baseURL          string
	apiKey           string
	httpClient       *http.Client
	limiter          *RateLimiter
	wallTimeout      time.Duration
	firstDataTimeout time.Duration
}

// NewClient builds a streaming Client with the given base URL, key, and RPM limit.
func NewClient(baseURL, apiKey string, rpm int) *Client {
	return &Client{
		baseURL:          strings.TrimRight(baseURL, "/"),
		apiKey:           apiKey,
		httpClient:       NewHTTPClient(20 * time.Second),
		limiter:          NewRateLimiter(rpm),
		wallTimeout:      150 * time.Second,
		firstDataTimeout: 35 * time.Second,
	}
}

// SetWallTimeout overrides the per-request wall-clock deadline (useful in tests).
func (c *Client) SetWallTimeout(d time.Duration) {
	c.wallTimeout = d
}

// SetFirstDataTimeout overrides the maximum wait before the first SSE data chunk arrives.
func (c *Client) SetFirstDataTimeout(d time.Duration) {
	c.firstDataTimeout = d
}

// ChatWithFallback calls primaryModel first and falls back to fallbackModel only on
// non-canceled, non-antibot upstream failures. Returns the response and model used.
func (c *Client) ChatWithFallback(
	ctx context.Context,
	primaryModel, fallbackModel string,
	req ChatRequest,
	onFallback func(err error),
) (Response, string, error) {
	req.Model = primaryModel
	resp, err := c.Chat(ctx, req)
	if err == nil {
		return resp, primaryModel, nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, ErrAntiBot) || fallbackModel == "" || fallbackModel == primaryModel {
		return Response{}, primaryModel, err
	}
	if onFallback != nil {
		onFallback(err)
	}
	req.Model = fallbackModel
	resp2, err2 := c.Chat(ctx, req)
	if err2 != nil {
		return Response{}, fallbackModel, err2
	}
	return resp2, fallbackModel, nil
}

// Chat sends a streaming chat completion request with retry on transient errors.
func (c *Client) Chat(ctx context.Context, req ChatRequest) (Response, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return Response{}, err
		}
		resp, retryable, err := c.doChatOnce(ctx, req)
		if err == nil {
			return resp, nil
		}
		if errors.Is(err, ErrAntiBot) || errors.Is(err, context.Canceled) || !retryable {
			return Response{}, err
		}
		lastErr = err
		backoff := time.Duration(1<<attempt) * time.Second
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Response{}, ctx.Err()
		case <-timer.C:
		}
	}
	return Response{}, lastErr
}

func (c *Client) doChatOnce(ctx context.Context, req ChatRequest) (Response, bool, error) {
	for _, includeStreamOptions := range []bool{true, false} {
		resp, retryStreamOpts, retryTransient, err := c.sendStreamRequest(ctx, req, includeStreamOptions)
		if err == nil {
			return resp, false, nil
		}
		if retryStreamOpts && includeStreamOptions {
			continue
		}
		return Response{}, retryTransient, err
	}
	return Response{}, false, errors.New("unexpected exhaustion of stream_options fallback")
}

func (c *Client) sendStreamRequest(
	ctx context.Context,
	req ChatRequest,
	includeStreamOptions bool,
) (respOut Response, retryStreamOpts bool, retryTransient bool, err error) {
	reqCtx, cancel := context.WithTimeout(ctx, c.wallTimeout)
	defer cancel()

	streamCtx, streamCancel := context.WithCancel(reqCtx)
	defer streamCancel()

	var timedOut atomic.Bool
	var firstDataTimer *time.Timer
	if c.firstDataTimeout > 0 {
		firstDataTimer = time.AfterFunc(c.firstDataTimeout, func() {
			timedOut.Store(true)
			streamCancel()
		})
		defer firstDataTimer.Stop()
	}
	var firstDataOnce sync.Once
	markFirstData := func() {
		firstDataOnce.Do(func() {
			if firstDataTimer != nil {
				firstDataTimer.Stop()
			}
		})
	}

	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = 4096
	}
	payload := map[string]any{
		"model":       req.Model,
		"messages":    req.Messages,
		"temperature": req.Temperature,
		"max_tokens":  maxTok,
		"stream":      true,
	}
	if includeStreamOptions {
		payload["stream_options"] = map[string]any{"include_usage": true}
	}
	if len(req.Tools) > 0 {
		payload["tools"] = req.Tools
		payload["tool_choice"] = "auto"
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return Response{}, false, false, err
	}

	httpReq, err := http.NewRequestWithContext(streamCtx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return Response{}, false, false, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream, application/json")
	httpReq.Header.Set("User-Agent", "ngdtin979agent/1.0")

	t0 := time.Now()
	httpResp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return Response{}, false, false, ctx.Err()
		}
		if timedOut.Load() {
			return Response{}, false, true, fmt.Errorf("timed out after %s waiting for first SSE data chunk from %s (keepalives only)", c.firstDataTimeout, req.Model)
		}
		return Response{}, false, true, fmt.Errorf("request to %s failed: %w", req.Model, err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		errRaw, _ := io.ReadAll(io.LimitReader(httpResp.Body, 8192))
		errText := string(errRaw)
		if isAntiBot(httpResp.Header, errText) {
			return Response{}, false, false, fmt.Errorf("%w (HTTP %d)", ErrAntiBot, httpResp.StatusCode)
		}
		if includeStreamOptions && httpResp.StatusCode == http.StatusBadRequest && strings.Contains(strings.ToLower(errText), "stream_options") {
			return Response{}, true, false, errors.New("stream_options unsupported")
		}
		transient := httpResp.StatusCode == http.StatusTooManyRequests || httpResp.StatusCode >= 500
		snippet := strings.TrimSpace(errText)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return Response{}, false, transient, fmt.Errorf("HTTP %d from %s: %s", httpResp.StatusCode, req.Model, snippet)
	}

	ctype := strings.ToLower(httpResp.Header.Get("Content-Type"))
	var parsed Response
	if strings.Contains(ctype, "text/event-stream") {
		parsed, err = parseSSE(streamCtx, httpResp.Body, httpResp.Header, markFirstData, req.OnText, req.OnReasoning)
	} else {
		markFirstData()
		raw, readErr := io.ReadAll(io.LimitReader(httpResp.Body, 2*1024*1024))
		if readErr != nil {
			return Response{}, false, true, readErr
		}
		parsed, err = parseJSONBody(raw, httpResp.Header, req.OnText, req.OnReasoning)
	}
	if err != nil {
		if timedOut.Load() {
			return Response{}, false, true, fmt.Errorf("timed out after %s waiting for first SSE data chunk from %s (keepalives only)", c.firstDataTimeout, req.Model)
		}
		return Response{}, false, !errors.Is(err, ErrAntiBot) && ctx.Err() == nil, err
	}

	parsed.Latency = time.Since(t0)
	if parsed.Model == "" {
		parsed.Model = req.Model
	}
	if parsed.Content == "" && parsed.Reasoning == "" && len(parsed.ToolCalls) == 0 {
		return Response{}, false, true, fmt.Errorf("empty stream response from %s (only keepalives received)", req.Model)
	}
	return parsed, false, false, nil
}

func parseSSE(
	ctx context.Context,
	body io.Reader,
	hdrs http.Header,
	onFirstData func(),
	onText func(string),
	onReasoning func(string),
) (Response, error) {
	var contentBuf, reasonBuf strings.Builder
	toolAcc := make(map[int]*ToolCall)
	var usage *Usage
	var respModel string

	reader := bufio.NewReaderSize(body, 32*1024)
	for {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, ":") {
				if isAntiBot(hdrs, trimmed) {
					return Response{}, ErrAntiBot
				}
				if strings.HasPrefix(trimmed, "data:") {
					if onFirstData != nil {
						onFirstData()
					}
					dataStr := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
					if dataStr == "[DONE]" {
						break
					}
					applySSEChunk(dataStr, &respModel, &usage, &contentBuf, &reasonBuf, toolAcc, onText, onReasoning)
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return Response{}, err
		}
	}

	return Response{
		Content:   contentBuf.String(),
		Reasoning: reasonBuf.String(),
		ToolCalls: finalizeToolCalls(toolAcc),
		Usage:     usage,
		Model:     respModel,
	}, nil
}

func applySSEChunk(
	dataStr string,
	respModel *string,
	usage **Usage,
	contentBuf *strings.Builder,
	reasonBuf *strings.Builder,
	toolAcc map[int]*ToolCall,
	onText func(string),
	onReasoning func(string),
) {
	var chunk struct {
		Model   string `json:"model"`
		Usage   *Usage `json:"usage"`
		Choices []struct {
			Delta struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				Reasoning        string `json:"reasoning"`
				ToolCalls        []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(dataStr), &chunk); err != nil {
		return
	}
	if *respModel == "" && chunk.Model != "" {
		*respModel = chunk.Model
	}
	if chunk.Usage != nil {
		*usage = chunk.Usage
	}
	for _, ch := range chunk.Choices {
		if ch.Delta.Content != "" {
			contentBuf.WriteString(ch.Delta.Content)
			if onText != nil {
				onText(ch.Delta.Content)
			}
		}
		reason := ch.Delta.ReasoningContent
		if reason == "" {
			reason = ch.Delta.Reasoning
		}
		if reason != "" {
			reasonBuf.WriteString(reason)
			if onReasoning != nil {
				onReasoning(reason)
			}
		}
		for _, tc := range ch.Delta.ToolCalls {
			slot, ok := toolAcc[tc.Index]
			if !ok {
				slot = &ToolCall{Type: "function"}
				toolAcc[tc.Index] = slot
			}
			if tc.ID != "" {
				slot.ID = tc.ID
			}
			if tc.Type != "" {
				slot.Type = tc.Type
			}
			slot.Function.Name += tc.Function.Name
			slot.Function.Arguments += tc.Function.Arguments
		}
	}
}

func finalizeToolCalls(acc map[int]*ToolCall) []ToolCall {
	if len(acc) == 0 {
		return nil
	}
	indices := make([]int, 0, len(acc))
	for idx := range acc {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	calls := make([]ToolCall, 0, len(indices))
	for pos, idx := range indices {
		tc := *acc[idx]
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call_%d", pos)
		}
		if tc.Type == "" {
			tc.Type = "function"
		}
		calls = append(calls, tc)
	}
	return calls
}

func parseJSONBody(
	raw []byte,
	hdrs http.Header,
	onText func(string),
	onReasoning func(string),
) (Response, error) {
	text := string(raw)
	if isAntiBot(hdrs, text) {
		return Response{}, ErrAntiBot
	}
	var payload struct {
		Model   string `json:"model"`
		Usage   *Usage `json:"usage"`
		Choices []struct {
			Message struct {
				Content          string     `json:"content"`
				ReasoningContent string     `json:"reasoning_content"`
				Reasoning        string     `json:"reasoning"`
				ToolCalls        []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		snippet := strings.TrimSpace(text)
		if len(snippet) > 240 {
			snippet = snippet[:240]
		}
		return Response{}, fmt.Errorf("non-JSON response: %s", snippet)
	}
	if len(payload.Choices) == 0 {
		return Response{}, fmt.Errorf("API response missing choices")
	}
	msg := payload.Choices[0].Message
	reason := msg.ReasoningContent
	if reason == "" {
		reason = msg.Reasoning
	}
	if reason != "" && onReasoning != nil {
		onReasoning(reason)
	}
	if msg.Content != "" && onText != nil {
		onText(msg.Content)
	}
	return Response{
		Content:   msg.Content,
		Reasoning: reason,
		ToolCalls: msg.ToolCalls,
		Usage:     payload.Usage,
		Model:     payload.Model,
	}, nil
}

func isAntiBot(hdrs http.Header, body string) bool {
	if hdrs != nil && hdrs.Get("Cf-Mitigated") != "" {
		return true
	}
	low := strings.ToLower(body)
	for _, marker := range antiBotMarkers {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

// ParseFallbackToolCalls extracts XML-wrapped JSON tool calls (<tool_call>) and
// <function_calls><invoke name="...">...</invoke></function_calls> blocks when native tool_calls is empty.
func ParseFallbackToolCalls(text string) (string, []ToolCall) {
	var calls []ToolCall
	cleaned := text

	if matches := fallbackToolCallRe.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		for _, m := range matches {
			var raw struct {
				Name      string `json:"name"`
				Arguments any    `json:"arguments"`
			}
			if err := json.Unmarshal([]byte(m[1]), &raw); err != nil || strings.TrimSpace(raw.Name) == "" {
				continue
			}
			argJSON := "{}"
			switch v := raw.Arguments.(type) {
			case string:
				argJSON = v
			case nil:
				argJSON = "{}"
			default:
				if b, err := json.Marshal(v); err == nil {
					argJSON = string(b)
				}
			}
			calls = append(calls, ToolCall{
				ID:   fmt.Sprintf("fallback_%d", len(calls)),
				Type: "function",
				Function: ToolFunction{
					Name:      strings.TrimSpace(raw.Name),
					Arguments: argJSON,
				},
			})
		}
		if len(calls) > 0 {
			cleaned = fallbackToolCallRe.ReplaceAllString(cleaned, "")
		}
	}

	if xmlBlocks := fallbackFnCallsRe.FindAllStringSubmatch(text, -1); len(xmlBlocks) > 0 {
		beforeLen := len(calls)
		for _, blk := range xmlBlocks {
			for _, inv := range fallbackInvokeRe.FindAllStringSubmatch(blk[1], -1) {
				nameMatch := xmlAttrNameRe.FindStringSubmatch(inv[1])
				if len(nameMatch) < 2 || strings.TrimSpace(nameMatch[1]) == "" {
					continue
				}
				params := make(map[string]any)
				for _, pm := range fallbackParamRe.FindAllStringSubmatch(inv[2], -1) {
					attrs := pm[1]
					pNameMatch := xmlAttrNameRe.FindStringSubmatch(attrs)
					if len(pNameMatch) < 2 {
						continue
					}
					pName := pNameMatch[1]
					pVal := pm[2]
					if strings.Contains(attrs, `string="true"`) {
						params[pName] = pVal
					} else {
						params[pName] = parseCoercedXMLValue(pVal)
					}
				}
				argBytes, err := json.Marshal(params)
				if err != nil {
					argBytes = []byte("{}")
				}
				calls = append(calls, ToolCall{
					ID:   fmt.Sprintf("fallback_%d", len(calls)),
					Type: "function",
					Function: ToolFunction{
						Name:      strings.TrimSpace(nameMatch[1]),
						Arguments: string(argBytes),
					},
				})
			}
		}
		if len(calls) > beforeLen {
			cleaned = fallbackFnCallsRe.ReplaceAllString(cleaned, "")
		}
	}

	if len(calls) == 0 {
		return text, nil
	}
	return strings.TrimSpace(cleaned), calls
}

func parseCoercedXMLValue(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "true" {
		return true
	}
	if trimmed == "false" {
		return false
	}
	if trimmed != "" {
		if n, err := strconv.Atoi(trimmed); err == nil && strconv.Itoa(n) == trimmed {
			return n
		}
	}
	return raw
}
