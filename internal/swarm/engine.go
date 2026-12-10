package swarm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/config"
	"github.com/ngdtin979/ngdtin979agent/internal/contextmgr"
	"github.com/ngdtin979/ngdtin979agent/internal/llm"
	"github.com/ngdtin979/ngdtin979agent/internal/tools"
)

const (
	maxSwarmTasks      = 6
	maxWorkerParallel  = 3
	maxCoordinatorStep = 10
	maxWorkerSteps     = 18
	maxVerifierSteps   = 12
)

const coordinatorPrompt = `You are the Swarm Coordinator (claude-opus-5-5) in ngdtin979agent.
Workspace: %s

Your job:
1. Inspect the workspace quickly with read-only tools if needed.
2. Call spawn_swarm(goal=..., tasks_json=...) where tasks_json is a compact JSON array string of 1 to 6 tasks for parallel claude-sonnet-5-5 workers:
   [{"id":"t1","worker":"w1","title":"...","owned_paths":["file.txt"],"depends_on":[],"instructions":"..."}]
3. Give non-overlapping owned_paths whenever tasks run in parallel, set depends_on only where strict ordering is required, and specify exact verification steps in instructions.`

const workerPrompt = `You are Swarm Worker "%s" (claude-sonnet-5-5) in ngdtin979agent.
Workspace: %s
Swarm Goal: %s
Permissions: FULL AUTO (--dangerously-skip-permissions).

Assigned Task (%s): %s
Owned paths: %s
Instructions:
%s

Rules:
1. Read recent sibling notes with read_board(since_seq=0) if relevant, and post key contracts/milestones with post_board.
2. Implement and verify your changes thoroughly using workspace tools.
3. Call finish_task(summary=..., files_changed="path1, path2") when done.`

const verifierPrompt = `You are the Swarm Verifier (claude-opus-5-5) in ngdtin979agent.
Workspace: %s
Goal: %s

Review worker summaries, changed files, and run verification/test commands.
- If all deliverables are present, accurate, and verified, call approve_swarm(summary=...).
- If anything is broken or missing, call reject_swarm(issues=...) with exact fixes required.`

// Engine runs and tracks Swarm missions in a workspace.
type Engine struct {
	Client    *llm.Client
	Workspace string
	Out       io.Writer
	Locker    *tools.PathLocker

	mu          sync.RWMutex
	outMu       sync.Mutex
	activeStore *Store
}

func (e *Engine) logf(format string, args ...any) {
	e.outMu.Lock()
	defer e.outMu.Unlock()
	_, _ = fmt.Fprintf(e.Out, format, args...)
}

// NewEngine initializes a workspace Swarm engine.
func NewEngine(client *llm.Client, workspace string, out io.Writer) *Engine {
	if out == nil {
		out = os.Stdout
	}
	return &Engine{
		Client:    client,
		Workspace: workspace,
		Out:       out,
		Locker:    tools.NewPathLocker(),
	}
}

// ActiveStore returns the currently running or most recent in-memory Store, if any.
func (e *Engine) ActiveStore() *Store {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeStore
}

// CurrentSnapshot returns either the live in-memory run or the latest persisted run on disk.
func (e *Engine) CurrentSnapshot() (RunState, error) {
	if st := e.ActiveStore(); st != nil {
		return st.Snapshot(), nil
	}
	return LoadLatest(e.Workspace)
}

// Run executes a full Coordinator -> Parallel Workers DAG -> Verifier swarm mission.
func (e *Engine) Run(ctx context.Context, goal string) (RunState, error) {
	store, err := NewStore(e.Workspace, goal)
	if err != nil {
		return RunState{}, err
	}
	e.mu.Lock()
	e.activeStore = store
	e.mu.Unlock()

	tracker := tools.NewChangeTracker()
	store.Post("coordinator", "status", fmt.Sprintf("Planning swarm mission: %s", goal))
	e.logf("\n[Swarm Coordinator: %s] Planning DAG...\n", config.PlannerModel)

	spawnGoal, tasks, directReply, err := e.runCoordinator(ctx, store, tracker, goal)
	if err != nil {
		status := RunFailed
		if errors.Is(err, context.Canceled) {
			status = RunCanceled
		}
		store.Update(func(st *RunState) {
			st.Status = status
			st.Summary = err.Error()
		})
		return store.Snapshot(), err
	}

	if len(tasks) == 0 {
		store.Update(func(st *RunState) {
			st.Status = RunCompleted
			st.Summary = directReply
		})
		store.Post("coordinator", "done", directReply)
		return store.Snapshot(), nil
	}

	if strings.TrimSpace(spawnGoal) == "" {
		spawnGoal = goal
	}
	tasks = sanitizeTaskDAG(tasks)
	store.Update(func(st *RunState) {
		st.Goal = spawnGoal
		st.Status = RunRunning
		st.Tasks = tasks
		for _, t := range tasks {
			st.Workers[t.Worker] = WorkerState{
				Name:      t.Worker,
				Model:     config.ExecutorModel,
				TaskID:    t.ID,
				Status:    WorkerWaiting,
				UpdatedAt: time.Now().UTC(),
			}
		}
	})
	store.Post("coordinator", "plan", fmt.Sprintf("Spawned %d tasks across parallel workers (%s).", len(tasks), config.ExecutorModel))
	e.logf("  -> Spawned %d tasks for %s workers\n", len(tasks), config.ExecutorModel)

	if err := e.runDAG(ctx, store, tracker); err != nil {
		status := RunFailed
		if errors.Is(err, context.Canceled) {
			status = RunCanceled
		}
		store.Update(func(st *RunState) {
			st.Status = status
			st.FilesChanged = tracker.List()
			st.Summary = err.Error()
		})
		return store.Snapshot(), err
	}

	store.Update(func(st *RunState) {
		st.Status = RunVerifying
		st.FilesChanged = tracker.List()
	})
	e.logf("\n[Swarm Verifier: %s] Reviewing deliverables...\n", config.PlannerModel)

	approved, verText, err := e.runVerifier(ctx, store, tracker)
	if err != nil {
		store.Update(func(st *RunState) {
			st.Status = RunFailed
			st.Summary = err.Error()
			st.FilesChanged = tracker.List()
		})
		return store.Snapshot(), err
	}

	if !approved {
		store.Update(func(st *RunState) {
			st.Status = RunFixing
		})
		store.Post("verifier", "reject", verText)
		e.logf("  -> Verifier requested fixes; running targeted fix worker...\n")
		fixTask := TaskState{
			ID:           "fix-1",
			Worker:       "fix-worker",
			Title:        "Resolve Verifier issues",
			Instructions: "Fix all issues reported by the Verifier and verify:\n" + verText,
			Status:       TaskPending,
		}
		store.Update(func(st *RunState) {
			st.Tasks = append(st.Tasks, fixTask)
			st.Workers[fixTask.Worker] = WorkerState{
				Name:      fixTask.Worker,
				Model:     config.ExecutorModel,
				TaskID:    fixTask.ID,
				Status:    WorkerWaiting,
				UpdatedAt: time.Now().UTC(),
			}
		})
		_ = e.executeTaskWithRetry(ctx, store, tracker, fixTask)

		store.Update(func(st *RunState) {
			st.Status = RunVerifying
			st.FilesChanged = tracker.List()
		})
		approved, verText, err = e.runVerifier(ctx, store, tracker)
		if err != nil {
			store.Update(func(st *RunState) {
				st.Status = RunFailed
				st.Summary = err.Error()
			})
			return store.Snapshot(), err
		}
	}

	finalStatus := RunCompleted
	if !approved {
		finalStatus = RunFailed
	}
	store.Update(func(st *RunState) {
		st.Status = finalStatus
		st.Summary = verText
		st.FilesChanged = tracker.List()
	})
	store.Post("verifier", "final", verText)
	return store.Snapshot(), nil
}

func (e *Engine) runCoordinator(
	ctx context.Context,
	store *Store,
	tracker *tools.ChangeTracker,
	goal string,
) (string, []TaskState, string, error) {
	defs := tools.DefsForRole(tools.RoleSwarmCoordinator)
	allowed := tools.AllowedSet(defs)
	env := tools.Env{
		Workspace:  e.Workspace,
		Locker:     e.Locker,
		Tracker:    tracker,
		Board:      store,
		AuthorName: "coordinator",
	}

	msgs := []llm.Message{
		{Role: "system", Content: fmt.Sprintf(coordinatorPrompt, e.Workspace)},
		{Role: "user", Content: goal},
	}

	for step := 0; step < maxCoordinatorStep; step++ {
		resp, usedModel, err := e.Client.ChatWithFallback(
			ctx,
			config.PlannerModel,
			config.ExecutorModel,
			llm.ChatRequest{
				Messages:    contextmgr.Compact(msgs, contextmgr.DefaultBudgetChars),
				Tools:       defs,
				Temperature: 0.2,
				MaxTokens:   4096,
			},
			func(fErr error) {
				e.logf("  [Fallback: %s unavailable (%v) -> using %s]\n", config.PlannerModel, fErr, config.ExecutorModel)
				store.Post("coordinator", "fallback", fmt.Sprintf("%s unavailable (%v); continuing with %s", config.PlannerModel, fErr, config.ExecutorModel))
			},
		)
		if err != nil {
			return "", nil, "", err
		}
		if usedModel != config.PlannerModel {
			store.Update(func(st *RunState) {
				st.CoordinatorModel = usedModel
			})
		}
		recordUsage(store, "", resp.Usage)

		content := resp.Content
		calls := resp.ToolCalls
		if len(calls) == 0 && content != "" {
			content, calls = llm.ParseFallbackToolCalls(content)
		}
		if len(calls) == 0 {
			if rawGoal, rawTasks, ok := parseRawTasksFallback(content); ok {
				return rawGoal, rawTasks, "", nil
			}
			return "", nil, content, nil
		}

		var aContent any
		if content != "" {
			aContent = content
		}
		msgs = append(msgs, llm.Message{Role: "assistant", Content: aContent, ToolCalls: calls})

		for _, tc := range calls {
			if tc.Function.Name == "spawn_swarm" {
				parsedGoal, tasks, parseErr := parseSpawnSwarmArgs(tc.Function.Arguments)
				if parseErr != nil {
					msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: fmt.Sprintf("Error parsing spawn_swarm: %v", parseErr)})
					continue
				}
				msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: "Swarm spawned."})
				return parsedGoal, tasks, "", nil
			}
			res := tools.Execute(ctx, env, allowed, tc.Function.Name, tc.Function.Arguments)
			msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: res})
		}
	}
	return "", nil, "", errors.New("coordinator exceeded max steps without spawning swarm")
}

func (e *Engine) runDAG(ctx context.Context, store *Store, tracker *tools.ChangeTracker) error {
	sem := make(chan struct{}, maxWorkerParallel)
	doneCh := make(chan string, maxSwarmTasks)

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		var toLaunch []TaskState

		store.Update(func(st *RunState) {
			statusByID := make(map[string]TaskStatus, len(st.Tasks))
			for _, t := range st.Tasks {
				statusByID[t.ID] = t.Status
			}
			for i := range st.Tasks {
				t := &st.Tasks[i]
				if t.Status != TaskPending {
					continue
				}
				ready := true
				blocked := false
				for _, dep := range t.DependsOn {
					ds := statusByID[dep]
					if ds == TaskFailed || ds == TaskSkipped {
						blocked = true
						break
					}
					if ds != TaskDone {
						ready = false
					}
				}
				if blocked {
					t.Status = TaskSkipped
					t.Error = "skipped because dependency failed"
					if w, ok := st.Workers[t.Worker]; ok {
						w.Status = WorkerFailed
						w.LastMessage = t.Error
						w.UpdatedAt = time.Now().UTC()
						st.Workers[t.Worker] = w
					}
					continue
				}
				if ready {
					t.Status = TaskRunning
					t.StartedAt = time.Now().UTC()
					toLaunch = append(toLaunch, *t)
				}
			}
		})

		for _, task := range toLaunch {
			tCopy := task
			go func() {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					doneCh <- tCopy.ID
					return
				}
				_ = e.executeTaskWithRetry(ctx, store, tracker, tCopy)
				doneCh <- tCopy.ID
			}()
		}

		snap := store.Snapshot()
		pendingOrRunning := 0
		for _, t := range snap.Tasks {
			if t.Status == TaskPending || t.Status == TaskRunning {
				pendingOrRunning++
			}
		}
		if pendingOrRunning == 0 && len(toLaunch) == 0 {
			final := store.Snapshot()
			var failures []string
			for _, task := range final.Tasks {
				if task.Status == TaskFailed || task.Status == TaskSkipped {
					failures = append(failures, fmt.Sprintf("%s: %s", task.ID, task.Error))
				}
			}
			if len(failures) > 0 {
				return fmt.Errorf("swarm tasks did not complete: %s", strings.Join(failures, "; "))
			}
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-doneCh:
		}
	}
}

func (e *Engine) executeTaskWithRetry(
	ctx context.Context,
	store *Store,
	tracker *tools.ChangeTracker,
	task TaskState,
) error {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		err = e.executeSingleTask(ctx, store, tracker, task)
		if err == nil || errors.Is(err, llm.ErrAntiBot) || errors.Is(err, context.Canceled) {
			return err
		}
		store.Post(task.Worker, "retry", fmt.Sprintf("Task %s transient error (%v), retrying once...", task.ID, err))
	}
	store.Update(func(st *RunState) {
		for i := range st.Tasks {
			if st.Tasks[i].ID == task.ID {
				st.Tasks[i].Status = TaskFailed
				st.Tasks[i].Error = err.Error()
				st.Tasks[i].FinishedAt = time.Now().UTC()
			}
		}
		if w, ok := st.Workers[task.Worker]; ok {
			w.Status = WorkerFailed
			w.CurrentTool = ""
			w.LastMessage = err.Error()
			w.UpdatedAt = time.Now().UTC()
			st.Workers[task.Worker] = w
		}
	})
	return err
}

func (e *Engine) executeSingleTask(
	ctx context.Context,
	store *Store,
	tracker *tools.ChangeTracker,
	task TaskState,
) error {
	defs := tools.DefsForRole(tools.RoleSwarmWorker)
	allowed := tools.AllowedSet(defs)
	env := tools.Env{
		Workspace:  e.Workspace,
		Locker:     e.Locker,
		Tracker:    tracker,
		Board:      store,
		AuthorName: task.Worker,
	}

	snap := store.Snapshot()
	sys := fmt.Sprintf(
		workerPrompt,
		task.Worker,
		e.Workspace,
		snap.Goal,
		task.ID,
		task.Title,
		strings.Join(task.OwnedPaths, ", "),
		task.Instructions,
	)
	msgs := []llm.Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: fmt.Sprintf("Execute task %s (%s) now.", task.ID, task.Title)},
	}

	store.Update(func(st *RunState) {
		if w, ok := st.Workers[task.Worker]; ok {
			w.Status = WorkerWorking
			w.TaskID = task.ID
			w.CurrentTool = "thinking"
			w.UpdatedAt = time.Now().UTC()
			st.Workers[task.Worker] = w
		}
	})
	e.logf("  [Worker %s] Started %s: %s\n", task.Worker, task.ID, task.Title)

	for step := 0; step < maxWorkerSteps; step++ {
		resp, err := e.Client.Chat(ctx, llm.ChatRequest{
			Model:       config.ExecutorModel,
			Messages:    contextmgr.Compact(msgs, contextmgr.DefaultBudgetChars),
			Tools:       defs,
			Temperature: 0.2,
			MaxTokens:   4096,
		})
		if err != nil {
			return err
		}
		recordUsage(store, task.Worker, resp.Usage)

		content := resp.Content
		calls := resp.ToolCalls
		if len(calls) == 0 && content != "" {
			content, calls = llm.ParseFallbackToolCalls(content)
		}
		if len(calls) == 0 {
			completeTask(store, tracker, task, content, nil)
			e.logf("  [Worker %s] Done %s\n", task.Worker, task.ID)
			return nil
		}

		var aContent any
		if content != "" {
			aContent = content
		}
		msgs = append(msgs, llm.Message{Role: "assistant", Content: aContent, ToolCalls: calls})

		for _, tc := range calls {
			if tc.Function.Name == "finish_task" {
				summary, filesChanged := parseFinishTaskArgs(tc.Function.Arguments)
				completeTask(store, tracker, task, summary, filesChanged)
				store.Post(task.Worker, "done", fmt.Sprintf("Finished %s: %s", task.ID, summary))
				e.logf("  [Worker %s] Finished %s\n", task.Worker, task.ID)
				return nil
			}

			store.Update(func(st *RunState) {
				if w, ok := st.Workers[task.Worker]; ok {
					w.CurrentTool = tc.Function.Name
					w.UpdatedAt = time.Now().UTC()
					st.Workers[task.Worker] = w
				}
			})

			res := tools.Execute(ctx, env, allowed, tc.Function.Name, tc.Function.Arguments)
			msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: res})
		}
	}

	completeTask(store, tracker, task, "Completed max worker steps", nil)
	return nil
}

func completeTask(
	store *Store,
	tracker *tools.ChangeTracker,
	task TaskState,
	summary string,
	files []string,
) {
	store.Update(func(st *RunState) {
		for i := range st.Tasks {
			if st.Tasks[i].ID == task.ID {
				st.Tasks[i].Status = TaskDone
				st.Tasks[i].Summary = summary
				st.Tasks[i].FilesChanged = files
				st.Tasks[i].FinishedAt = time.Now().UTC()
			}
		}
		if w, ok := st.Workers[task.Worker]; ok {
			w.Status = WorkerDone
			w.CurrentTool = ""
			w.LastMessage = summary
			w.UpdatedAt = time.Now().UTC()
			st.Workers[task.Worker] = w
		}
		st.FilesChanged = tracker.List()
	})
}

func (e *Engine) runVerifier(
	ctx context.Context,
	store *Store,
	tracker *tools.ChangeTracker,
) (bool, string, error) {
	defs := tools.DefsForRole(tools.RoleSwarmVerifier)
	allowed := tools.AllowedSet(defs)
	env := tools.Env{
		Workspace:  e.Workspace,
		Locker:     e.Locker,
		Tracker:    tracker,
		Board:      store,
		AuthorName: "verifier",
	}

	snap := store.Snapshot()
	var report strings.Builder
	fmt.Fprintf(&report, "Goal: %s\n\nTasks:\n", snap.Goal)
	for _, t := range snap.Tasks {
		fmt.Fprintf(&report, "- [%s] %s (%s): %s\n", t.Status, t.ID, t.Title, t.Summary)
	}
	if len(snap.FilesChanged) > 0 {
		fmt.Fprintf(&report, "\nChanged files:\n- %s\n", strings.Join(snap.FilesChanged, "\n- "))
	}

	msgs := []llm.Message{
		{Role: "system", Content: fmt.Sprintf(verifierPrompt, e.Workspace, snap.Goal)},
		{Role: "user", Content: report.String()},
	}

	for step := 0; step < maxVerifierSteps; step++ {
		resp, usedModel, err := e.Client.ChatWithFallback(
			ctx,
			config.PlannerModel,
			config.ExecutorModel,
			llm.ChatRequest{
				Messages:    contextmgr.Compact(msgs, contextmgr.DefaultBudgetChars),
				Tools:       defs,
				Temperature: 0.1,
				MaxTokens:   4096,
			},
			func(fErr error) {
				e.logf("  [Fallback: %s verifier unavailable (%v) -> using %s]\n", config.PlannerModel, fErr, config.ExecutorModel)
				store.Post("verifier", "fallback", fmt.Sprintf("%s unavailable (%v); verifying with %s", config.PlannerModel, fErr, config.ExecutorModel))
			},
		)
		if err != nil {
			return false, "", err
		}
		if usedModel != config.PlannerModel {
			store.Update(func(st *RunState) {
				st.VerifierModel = usedModel
			})
		}
		recordUsage(store, "", resp.Usage)

		content := resp.Content
		calls := resp.ToolCalls
		if len(calls) == 0 && content != "" {
			content, calls = llm.ParseFallbackToolCalls(content)
		}
		if len(calls) == 0 {
			return false, "verifier did not return an explicit approve_swarm or reject_swarm decision", nil
		}

		var aContent any
		if content != "" {
			aContent = content
		}
		msgs = append(msgs, llm.Message{Role: "assistant", Content: aContent, ToolCalls: calls})

		for _, tc := range calls {
			if tc.Function.Name == "approve_swarm" {
				var arg struct {
					Summary string `json:"summary"`
				}
				_ = json.Unmarshal([]byte(tc.Function.Arguments), &arg)
				if arg.Summary == "" {
					arg.Summary = "Swarm deliverables verified."
				}
				return true, arg.Summary, nil
			}
			if tc.Function.Name == "reject_swarm" {
				var arg struct {
					Issues string `json:"issues"`
				}
				_ = json.Unmarshal([]byte(tc.Function.Arguments), &arg)
				return false, arg.Issues, nil
			}
			res := tools.Execute(ctx, env, allowed, tc.Function.Name, tc.Function.Arguments)
			msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: res})
		}
	}
	return false, "verifier exceeded maximum steps without an explicit decision", nil
}

func recordUsage(store *Store, worker string, usage *llm.Usage) {
	store.Update(func(st *RunState) {
		st.Requests++
		tok := 0
		if usage != nil {
			tok = usage.TotalTokens
		}
		st.TotalTokens += tok
		if worker != "" {
			if w, ok := st.Workers[worker]; ok {
				w.Requests++
				w.Tokens += tok
				w.UpdatedAt = time.Now().UTC()
				st.Workers[worker] = w
			}
		}
	})
}

// sanitizeTaskDAG removes unknown dependency references and breaks cycles safely.
func sanitizeTaskDAG(tasks []TaskState) []TaskState {
	known := make(map[string]int, len(tasks))
	for i, t := range tasks {
		known[t.ID] = i
	}
	for i := range tasks {
		var cleanDeps []string
		for _, dep := range tasks[i].DependsOn {
			depIdx, ok := known[dep]
			if !ok || dep == tasks[i].ID {
				continue
			}
			// Keep only dependencies referencing earlier tasks or non-cyclic pairs.
			if depIdx < i || !reaches(tasks, known, dep, tasks[i].ID) {
				cleanDeps = append(cleanDeps, dep)
			}
		}
		tasks[i].DependsOn = cleanDeps
	}
	return tasks
}

func reaches(tasks []TaskState, idx map[string]int, start, target string) bool {
	seen := make(map[string]bool)
	stack := []string{start}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == target {
			return true
		}
		if seen[cur] {
			continue
		}
		seen[cur] = true
		pos, ok := idx[cur]
		if !ok {
			continue
		}
		stack = append(stack, tasks[pos].DependsOn...)
	}
	return false
}

type rawTaskDef struct {
	ID           string   `json:"id"`
	Worker       string   `json:"worker"`
	Title        string   `json:"title"`
	OwnedPaths   []string `json:"owned_paths"`
	DependsOn    []string `json:"depends_on"`
	Instructions string   `json:"instructions"`
}

func buildTaskStates(rawTasks []rawTaskDef) []TaskState {
	var tasks []TaskState
	for i, t := range rawTasks {
		if i >= maxSwarmTasks {
			break
		}
		id := strings.TrimSpace(t.ID)
		if id == "" {
			id = fmt.Sprintf("t%d", i+1)
		}
		worker := strings.TrimSpace(t.Worker)
		if worker == "" {
			worker = fmt.Sprintf("worker-%d", i+1)
		}
		tasks = append(tasks, TaskState{
			ID:           id,
			Worker:       worker,
			Title:        t.Title,
			OwnedPaths:   t.OwnedPaths,
			DependsOn:    t.DependsOn,
			Instructions: t.Instructions,
			Status:       TaskPending,
		})
	}
	return tasks
}

func stripJSONFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
	}
	return strings.TrimSpace(s)
}

func parseSpawnSwarmArgs(rawArgs string) (string, []TaskState, error) {
	var payload struct {
		Goal      string          `json:"goal"`
		TasksJSON string          `json:"tasks_json"`
		Tasks     json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &payload); err != nil {
		return "", nil, err
	}

	var rawTasks []rawTaskDef
	if trimmed := stripJSONFence(payload.TasksJSON); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &rawTasks); err != nil {
			return "", nil, fmt.Errorf("invalid tasks_json: %w", err)
		}
	} else if len(payload.Tasks) > 0 && string(payload.Tasks) != "null" {
		if err := json.Unmarshal(payload.Tasks, &rawTasks); err != nil {
			return "", nil, fmt.Errorf("invalid tasks array: %w", err)
		}
	}

	tasks := buildTaskStates(rawTasks)
	if len(tasks) == 0 {
		return "", nil, errors.New("spawn_swarm received zero tasks")
	}
	return payload.Goal, tasks, nil
}

func parseRawTasksFallback(content string) (string, []TaskState, bool) {
	trimmed := stripJSONFence(content)
	if trimmed == "" {
		return "", nil, false
	}
	if strings.HasPrefix(trimmed, "{") {
		if g, tasks, err := parseSpawnSwarmArgs(trimmed); err == nil && len(tasks) > 0 {
			return g, tasks, true
		}
	}
	start := strings.IndexByte(trimmed, '[')
	end := strings.LastIndexByte(trimmed, ']')
	if start >= 0 && end > start {
		var rawTasks []rawTaskDef
		if json.Unmarshal([]byte(trimmed[start:end+1]), &rawTasks) == nil {
			tasks := buildTaskStates(rawTasks)
			if len(tasks) > 0 {
				return "", tasks, true
			}
		}
	}
	return "", nil, false
}

func parseFinishTaskArgs(rawArgs string) (string, []string) {
	var doneArgs struct {
		Summary      string          `json:"summary"`
		FilesChanged json.RawMessage `json:"files_changed"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &doneArgs)
	summary := strings.TrimSpace(doneArgs.Summary)
	if summary == "" {
		summary = "Completed"
	}

	var files []string
	fc := strings.TrimSpace(string(doneArgs.FilesChanged))
	if strings.HasPrefix(fc, "[") {
		_ = json.Unmarshal(doneArgs.FilesChanged, &files)
	} else if strings.HasPrefix(fc, `"`) {
		var single string
		if json.Unmarshal(doneArgs.FilesChanged, &single) == nil {
			for _, part := range strings.Split(single, ",") {
				if p := strings.TrimSpace(part); p != "" {
					files = append(files, p)
				}
			}
		}
	}
	return summary, files
}
