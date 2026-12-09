package swarm

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/config"
)

// Store manages persisted swarm state, the JSONL message board, and live SSE subscribers.
type Store struct {
	mu     sync.RWMutex
	runDir string
	wsRoot string
	state  RunState
	board  []BoardPost
	subs   map[chan struct{}]struct{}
}

// SwarmBaseDir returns the per-workspace swarm state directory.
func SwarmBaseDir(workspace string) string {
	return filepath.Join(workspace, ".ngdtin979agent", "swarm")
}

// NewStore creates a new persisted swarm run store on disk.
func NewStore(workspace, goal string) (*Store, error) {
	now := time.Now().UTC()
	runID := fmt.Sprintf("swarm-%s", now.Format("20060102-150405"))
	baseDir := SwarmBaseDir(workspace)
	runDir := filepath.Join(baseDir, runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	_ = os.WriteFile(filepath.Join(baseDir, "latest_run.txt"), []byte(runID+"\n"), 0o644)

	s := &Store{
		runDir: runDir,
		wsRoot: workspace,
		subs:   make(map[chan struct{}]struct{}),
		state: RunState{
			RunID:            runID,
			Workspace:        workspace,
			Goal:             goal,
			Status:           RunPlanning,
			CoordinatorModel: config.PlannerModel,
			VerifierModel:    config.PlannerModel,
			Workers:          make(map[string]WorkerState),
			StartedAt:        now,
			UpdatedAt:        now,
		},
	}
	s.persistStateLocked()
	return s, nil
}

// RunDir returns the directory containing state.json and board.jsonl.
func (s *Store) RunDir() string {
	return s.runDir
}

// Subscribe returns a notification channel triggered whenever state or board changes.
func (s *Store) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 16)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()

	cancel := func() {
		s.mu.Lock()
		delete(s.subs, ch)
		close(ch)
		s.mu.Unlock()
	}
	return ch, cancel
}

func (s *Store) notifyLocked() {
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Post appends a message to the board (implements tools.BoardBridge).
func (s *Store) Post(author, kind, message string) string {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return "Error: empty board message."
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	post := BoardPost{
		Seq:       len(s.board) + 1,
		Timestamp: time.Now().UTC(),
		Author:    author,
		Kind:      kind,
		Message:   msg,
	}
	s.board = append(s.board, post)
	s.state.UpdatedAt = post.Timestamp

	if line, err := json.Marshal(post); err == nil {
		if f, err := os.OpenFile(filepath.Join(s.runDir, "board.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	s.persistStateLocked()
	s.notifyLocked()
	return fmt.Sprintf("Posted seq=%d", post.Seq)
}

// Read returns formatted board entries with seq > sinceSeq (implements tools.BoardBridge).
func (s *Store) Read(sinceSeq int) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var b strings.Builder
	for _, p := range s.board {
		if p.Seq <= sinceSeq {
			continue
		}
		fmt.Fprintf(&b, "[#%d %s @%s (%s)] %s\n", p.Seq, p.Timestamp.Format("15:04:05"), p.Author, p.Kind, p.Message)
	}
	if b.Len() == 0 {
		return "(no new board messages)"
	}
	return strings.TrimRight(b.String(), "\n")
}

// Update mutates state under lock, persists state.json, and notifies dashboard subscribers.
func (s *Store) Update(fn func(st *RunState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
	s.state.UpdatedAt = time.Now().UTC()
	s.persistStateLocked()
	s.notifyLocked()
}

// Snapshot returns a deep-enough copy of RunState safe for concurrent JSON/UI rendering.
func (s *Store) Snapshot() RunState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cp := s.state
	cp.Tasks = append([]TaskState(nil), s.state.Tasks...)
	cp.FilesChanged = append([]string(nil), s.state.FilesChanged...)
	cp.Workers = make(map[string]WorkerState, len(s.state.Workers))
	for k, v := range s.state.Workers {
		cp.Workers[k] = v
	}
	start := 0
	if len(s.board) > 100 {
		start = len(s.board) - 100
	}
	cp.Board = append([]BoardPost(nil), s.board[start:]...)
	return cp
}

func (s *Store) persistStateLocked() {
	cp := s.state
	cp.Board = nil
	data, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(s.runDir, ".state-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	_ = tmp.Close()
	_ = os.Rename(tmpName, filepath.Join(s.runDir, "state.json"))
}

// LoadLatest loads the most recent persisted swarm run from disk for dashboard inspection.
func LoadLatest(workspace string) (RunState, error) {
	baseDir := SwarmBaseDir(workspace)
	rawID, err := os.ReadFile(filepath.Join(baseDir, "latest_run.txt"))
	if err != nil {
		return RunState{}, err
	}
	runID := strings.TrimSpace(string(rawID))
	if runID == "" {
		return RunState{}, os.ErrNotExist
	}
	runDir := filepath.Join(baseDir, runID)
	rawState, err := os.ReadFile(filepath.Join(runDir, "state.json"))
	if err != nil {
		return RunState{}, err
	}
	var st RunState
	if err := json.Unmarshal(rawState, &st); err != nil {
		return RunState{}, err
	}
	if st.Workers == nil {
		st.Workers = make(map[string]WorkerState)
	}

	if bf, err := os.Open(filepath.Join(runDir, "board.jsonl")); err == nil {
		defer bf.Close()
		sc := bufio.NewScanner(bf)
		for sc.Scan() {
			var post BoardPost
			if json.Unmarshal(sc.Bytes(), &post) == nil {
				st.Board = append(st.Board, post)
			}
		}
	}
	return st, nil
}
