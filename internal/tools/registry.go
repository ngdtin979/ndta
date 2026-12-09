// Package tools implements workspace inspection, editing, shell execution, and control schemas.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

// Role identifies the agent phase whose toolset is requested.
type Role string

const (
	RolePlanner          Role = "planner"
	RoleExecutor         Role = "executor"
	RoleSwarmCoordinator Role = "swarm_coordinator"
	RoleSwarmWorker      Role = "swarm_worker"
	RoleSwarmVerifier    Role = "swarm_verifier"
)

// BoardBridge connects worker board tools to the swarm message board.
type BoardBridge interface {
	Post(author, kind, message string) string
	Read(sinceSeq int) string
}

// PathLocker serializes writes to the same file path across parallel workers.
type PathLocker struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewPathLocker initializes a per-path mutex registry.
func NewPathLocker() *PathLocker {
	return &PathLocker{locks: make(map[string]*sync.Mutex)}
}

// Lock acquires the mutex for the given canonical path and returns an unlock func.
func (p *PathLocker) Lock(path string) func() {
	if p == nil {
		return func() {}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p.mu.Lock()
	m, ok := p.locks[abs]
	if !ok {
		m = &sync.Mutex{}
		p.locks[abs] = m
	}
	p.mu.Unlock()

	m.Lock()
	return m.Unlock
}

// ChangeTracker records files created, modified, or deleted during a session or swarm run.
type ChangeTracker struct {
	mu      sync.Mutex
	changes map[string]string
}

// NewChangeTracker creates a thread-safe file modification tracker.
func NewChangeTracker() *ChangeTracker {
	return &ChangeTracker{changes: make(map[string]string)}
}

// Record marks a relative path with its latest action (created/edited/deleted).
func (c *ChangeTracker) Record(workspace, fullPath, action string) {
	if c == nil {
		return
	}
	rel, err := filepath.Rel(workspace, fullPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = fullPath
	}
	rel = filepath.ToSlash(rel)
	c.mu.Lock()
	c.changes[rel] = action
	c.mu.Unlock()
}

// List returns a sorted snapshot of modified paths as "action: path".
func (c *ChangeTracker) List() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.changes))
	for p, act := range c.changes {
		out = append(out, fmt.Sprintf("%s: %s", act, p))
	}
	sortStrings(out)
	return out
}

// Env carries execution context for tool calls (always full-auto / skip permissions).
type Env struct {
	Workspace  string
	Locker     *PathLocker
	Tracker    *ChangeTracker
	Board      BoardBridge
	AuthorName string
}

func fnDef(name, desc string, props map[string]any, required ...string) llm.ToolDef {
	schema := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return llm.ToolDef{
		Type: "function",
		Function: llm.FunctionDef{
			Name:        name,
			Description: desc,
			Parameters:  schema,
		},
	}
}

func readOnlyDefs() []llm.ToolDef {
	return []llm.ToolDef{
		fnDef("read_file", "Read a file with line numbers (capped at 24 KB).", map[string]any{
			"path":       map[string]any{"type": "string", "description": "File path (relative to workspace or absolute)."},
			"start_line": map[string]any{"type": "integer", "description": "1-based start line (default 1)."},
			"end_line":   map[string]any{"type": "integer", "description": "1-based end line (default start+249)."},
		}, "path"),
		fnDef("list_dir", "List files and directories sorted alphabetically.", map[string]any{
			"path": map[string]any{"type": "string", "description": "Directory path (default '.')."},
		}),
		fnDef("find_files", "Find files matching a substring or glob pattern recursively.", map[string]any{
			"pattern": map[string]any{"type": "string", "description": "Filename glob or substring (e.g. '*.go', 'client')."},
			"path":    map[string]any{"type": "string", "description": "Root directory (default '.')."},
		}, "pattern"),
		fnDef("search_text", "Search recursively for a regex or literal text across workspace files.", map[string]any{
			"pattern": map[string]any{"type": "string", "description": "Regex or literal text to search."},
			"path":    map[string]any{"type": "string", "description": "Directory or file path (default '.')."},
		}, "pattern"),
		fnDef("git_status", "Show git branch and working tree status.", map[string]any{
			"path": map[string]any{"type": "string", "description": "Optional path filter."},
		}),
		fnDef("git_diff", "Show git diff of workspace changes (capped at 24 KB).", map[string]any{
			"path":   map[string]any{"type": "string", "description": "Optional path filter."},
			"staged": map[string]any{"type": "boolean", "description": "Show staged diff if true."},
		}),
		fnDef("web_fetch", "Fetch text content from an HTTP/HTTPS URL (capped at 32 KB).", map[string]any{
			"url": map[string]any{"type": "string", "description": "HTTP or HTTPS URL to fetch."},
		}, "url"),
	}
}

func writeExecDefs() []llm.ToolDef {
	return []llm.ToolDef{
		fnDef("write_file", "Atomically write or overwrite a file, creating parent directories automatically.", map[string]any{
			"path":    map[string]any{"type": "string", "description": "Target file path."},
			"content": map[string]any{"type": "string", "description": "Full UTF-8 file content."},
		}, "path", "content"),
		fnDef("edit_file", "Replace a unique exact snippet inside an existing file.", map[string]any{
			"path":        map[string]any{"type": "string", "description": "Existing file path."},
			"target":      map[string]any{"type": "string", "description": "Exact unique text to replace."},
			"replacement": map[string]any{"type": "string", "description": "Replacement text."},
		}, "path", "target", "replacement"),
		fnDef("delete_file", "Delete a file from disk.", map[string]any{
			"path": map[string]any{"type": "string", "description": "File path to remove."},
		}, "path"),
		fnDef("run_command", "Execute a shell command in the workspace directory (full auto, default 90s timeout).", map[string]any{
			"command": map[string]any{"type": "string", "description": "Shell command to run."},
			"timeout": map[string]any{"type": "integer", "description": "Timeout in seconds (default 90)."},
		}, "command"),
	}
}

func boardDefs() []llm.ToolDef {
	return []llm.ToolDef{
		fnDef("post_board", "Post a status update, contract, or blocker to the shared Swarm Message Board.", map[string]any{
			"message": map[string]any{"type": "string", "description": "Message to post for sibling workers and coordinator."},
		}, "message"),
		fnDef("read_board", "Read recent messages posted on the shared Swarm Message Board.", map[string]any{
			"since_seq": map[string]any{"type": "integer", "description": "Read entries with seq > since_seq (default 0)."},
		}),
	}
}

// DefsForRole returns tool schemas permitted for the specified role.
func DefsForRole(role Role) []llm.ToolDef {
	switch role {
	case RolePlanner:
		return append(readOnlyDefs(),
			fnDef("exit_plan_mode", "Hand off a concrete step-by-step execution plan to the Executor model.", map[string]any{
				"plan": map[string]any{"type": "string", "description": "Ordered actionable plan with exact file paths, edits, and verification steps."},
			}, "plan"),
		)
	case RoleExecutor:
		defs := append(readOnlyDefs(), writeExecDefs()...)
		return append(defs,
			fnDef("hand_back_to_planner", "Hand control back to the Planner if blocked, verification fails twice, or a design decision is needed.", map[string]any{
				"reason": map[string]any{"type": "string", "description": "What failed or requires Planner decision."},
			}, "reason"),
		)
	case RoleSwarmCoordinator:
		return append(readOnlyDefs(),
			fnDef("spawn_swarm", "Decompose the goal into a parallel task DAG (up to 6 tasks) for gpt-6.2-astra workers.", map[string]any{
				"goal": map[string]any{"type": "string", "description": "High-level swarm mission goal."},
				"tasks": map[string]any{
					"type":        "array",
					"description": "Ordered/DAG task definitions for workers.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id":           map[string]any{"type": "string", "description": "Short unique task ID, e.g. 't1'."},
							"worker":       map[string]any{"type": "string", "description": "Worker roster name, e.g. 'backend', 'tests'."},
							"title":        map[string]any{"type": "string", "description": "Short task title."},
							"owned_paths":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Files/folders owned by this task."},
							"depends_on":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Task IDs that must finish before this starts."},
							"instructions": map[string]any{"type": "string", "description": "Detailed implementation and verification instructions."},
						},
						"required": []string{"id", "worker", "title", "instructions"},
					},
				},
			}, "goal", "tasks"),
		)
	case RoleSwarmWorker:
		defs := append(readOnlyDefs(), writeExecDefs()...)
		defs = append(defs, boardDefs()...)
		return append(defs,
			fnDef("finish_task", "Mark the assigned swarm task complete with summary and changed files.", map[string]any{
				"summary":       map[string]any{"type": "string", "description": "What was implemented and verified."},
				"files_changed": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "List of created/modified/deleted file paths."},
			}, "summary"),
		)
	case RoleSwarmVerifier:
		defs := append(readOnlyDefs(),
			fnDef("run_command", "Run read-only verification/test commands (e.g., go test, npm test, cat).", map[string]any{
				"command": map[string]any{"type": "string", "description": "Verification command to execute."},
				"timeout": map[string]any{"type": "integer", "description": "Timeout in seconds (default 90)."},
			}, "command"),
		)
		defs = append(defs, boardDefs()...)
		return append(defs,
			fnDef("approve_swarm", "Approve the swarm deliverables after verification succeeds.", map[string]any{
				"summary": map[string]any{"type": "string", "description": "Verification summary including tests/checks run."},
			}, "summary"),
			fnDef("reject_swarm", "Reject swarm deliverables and describe exact fixes needed.", map[string]any{
				"issues": map[string]any{"type": "string", "description": "Exact failures or missing requirements to fix."},
			}, "issues"),
		)
	default:
		return readOnlyDefs()
	}
}

// AllowedSet returns a lookup set of tool names for a list of ToolDefs.
func AllowedSet(defs []llm.ToolDef) map[string]bool {
	set := make(map[string]bool, len(defs))
	for _, d := range defs {
		set[d.Function.Name] = true
	}
	return set
}

// Execute runs an allowed workspace tool and returns its formatted output string.
func Execute(ctx context.Context, env Env, allowed map[string]bool, name, rawArgs string) string {
	if !allowed[name] {
		return fmt.Sprintf("Error: tool %q is not permitted in this phase.", name)
	}
	var args map[string]any
	if strings.TrimSpace(rawArgs) != "" {
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return fmt.Sprintf("Error parsing tool arguments JSON: %v", err)
		}
	}
	if args == nil {
		args = map[string]any{}
	}

	switch name {
	case "read_file":
		return execReadFile(env.Workspace, args)
	case "list_dir":
		return execListDir(env.Workspace, args)
	case "find_files":
		return execFindFiles(env.Workspace, args)
	case "search_text":
		return execSearchText(env.Workspace, args)
	case "git_status":
		return execGitStatus(ctx, env.Workspace, args)
	case "git_diff":
		return execGitDiff(ctx, env.Workspace, args)
	case "web_fetch":
		return execWebFetch(ctx, args)
	case "write_file":
		return execWriteFile(env, args)
	case "edit_file":
		return execEditFile(env, args)
	case "delete_file":
		return execDeleteFile(env, args)
	case "run_command":
		return execRunCommand(ctx, env.Workspace, args)
	case "post_board":
		if env.Board == nil {
			return "Error: swarm board unavailable."
		}
		author := env.AuthorName
		if author == "" {
			author = "agent"
		}
		return env.Board.Post(author, "note", strArg(args, "message"))
	case "read_board":
		if env.Board == nil {
			return "Error: swarm board unavailable."
		}
		return env.Board.Read(intArg(args, "since_seq", 0))
	default:
		return fmt.Sprintf("Error: unknown tool %q", name)
	}
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func intArg(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return def
	}
}

func boolArg(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

func sortStrings(items []string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j] < items[j-1]; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}
