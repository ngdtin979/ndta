package orchestrator

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

type threadFile struct {
	ID        string        `json:"id"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
	History   []llm.Message `json:"history"`
	Requests  int           `json:"requests"`
	Tokens    int           `json:"tokens"`
}

func ThreadPath(workspace, id string) string {
	return filepath.Join(workspace, ".ngdtin979agent", "threads", id+".json")
}

func NewThreadID() string { return "thread-" + time.Now().UTC().Format("20060102-150405.000000000") }

func (s *Session) SaveThread(path, id string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("thread path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	now := time.Now().UTC()
	data, err := json.MarshalIndent(threadFile{ID: id, CreatedAt: now, UpdatedAt: now, History: s.History, Requests: s.Requests, Tokens: s.Tokens}, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Session) LoadThread(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var thread threadFile
	if err := json.Unmarshal(raw, &thread); err != nil {
		return "", fmt.Errorf("parse thread %s: %w", path, err)
	}
	s.History = thread.History
	s.Requests = thread.Requests
	s.Tokens = thread.Tokens
	return thread.ID, nil
}

func (s *Session) ContextStats() (messages, chars, requests, tokens int) {
	return len(s.History), contextChars(s.History), s.Requests, s.Tokens
}

func contextChars(messages []llm.Message) int {
	total := 0
	for _, message := range messages {
		total += len(fmt.Sprint(message.Content))
		for _, call := range message.ToolCalls {
			total += len(call.Function.Name) + len(call.Function.Arguments)
		}
	}
	return total
}
