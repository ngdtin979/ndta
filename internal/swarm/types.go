// Package swarm implements a parallel DAG multi-agent coordinator, message board, and verifier.
package swarm

import "time"

// TaskStatus tracks lifecycle state of a DAG task.
type TaskStatus string

const (
	TaskPending TaskStatus = "pending"
	TaskRunning TaskStatus = "running"
	TaskDone    TaskStatus = "done"
	TaskFailed  TaskStatus = "failed"
	TaskSkipped TaskStatus = "skipped"
)

// WorkerStatus tracks live status of a worker agent.
type WorkerStatus string

const (
	WorkerWaiting WorkerStatus = "waiting"
	WorkerWorking WorkerStatus = "working"
	WorkerDone    WorkerStatus = "done"
	WorkerFailed  WorkerStatus = "failed"
)

// RunStatus tracks overall swarm run status.
type RunStatus string

const (
	RunPlanning  RunStatus = "planning"
	RunRunning   RunStatus = "running"
	RunVerifying RunStatus = "verifying"
	RunFixing    RunStatus = "fixing"
	RunCompleted RunStatus = "completed"
	RunFailed    RunStatus = "failed"
	RunCanceled  RunStatus = "canceled"
)

// TaskState describes a decomposed DAG task assigned to a worker.
type TaskState struct {
	ID           string     `json:"id"`
	Worker       string     `json:"worker"`
	Title        string     `json:"title"`
	OwnedPaths   []string   `json:"owned_paths,omitempty"`
	DependsOn    []string   `json:"depends_on,omitempty"`
	Instructions string     `json:"instructions"`
	Status       TaskStatus `json:"status"`
	Summary      string     `json:"summary,omitempty"`
	Error        string     `json:"error,omitempty"`
	FilesChanged []string   `json:"files_changed,omitempty"`
	StartedAt    time.Time  `json:"started_at,omitempty"`
	FinishedAt   time.Time  `json:"finished_at,omitempty"`
}

// WorkerState tracks live telemetry for one named swarm worker.
type WorkerState struct {
	Name        string       `json:"name"`
	Model       string       `json:"model"`
	TaskID      string       `json:"task_id"`
	Status      WorkerStatus `json:"status"`
	CurrentTool string       `json:"current_tool,omitempty"`
	Tokens      int          `json:"tokens"`
	Requests    int          `json:"requests"`
	LastMessage string       `json:"last_message,omitempty"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// BoardPost is a single entry on the persistent JSONL shared message board.
type BoardPost struct {
	Seq       int       `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Author    string    `json:"author"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
}

// RunState is the serializable snapshot of an entire swarm run.
type RunState struct {
	RunID            string                 `json:"run_id"`
	Workspace        string                 `json:"workspace"`
	Goal             string                 `json:"goal"`
	Status           RunStatus              `json:"status"`
	CoordinatorModel string                 `json:"coordinator_model"`
	VerifierModel    string                 `json:"verifier_model"`
	Tasks            []TaskState            `json:"tasks"`
	Workers          map[string]WorkerState `json:"workers"`
	FilesChanged     []string               `json:"files_changed"`
	Summary          string                 `json:"summary,omitempty"`
	StartedAt        time.Time              `json:"started_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
	TotalTokens      int                    `json:"total_tokens"`
	Requests         int                    `json:"requests"`
	Board            []BoardPost            `json:"board,omitempty"`
}
