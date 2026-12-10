package orchestrator

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const plannerSystemTemplate = `You are the Planner (claude-opus-5-5) in the ngdtin979agent dual-model Orchestrator.
Current workspace: %s
%s
Permissions mode: FULL AUTO (--dangerously-skip-permissions). All Executor actions run without prompts.

Rules:
1. You have read-only workspace tools (read_file, list_dir, find_files, search_text, git_status, git_diff, web_fetch) and exit_plan_mode.
2. For pure questions, explanations, or simple math/chat requiring NO file modifications or shell commands, answer directly without calling exit_plan_mode.
3. For tasks that create/edit/delete files or run shell commands, inspect relevant files if needed, then call exit_plan_mode(plan=...) with a clear, concrete, numbered plan specifying exact file paths and verification commands.
4. Never fabricate tool results or claim files were modified before Executor runs.`

const executorSystemTemplate = `You are the Executor (claude-sonnet-5-5) in the ngdtin979agent dual-model Orchestrator.
Current workspace: %s
Permissions mode: FULL AUTO (--dangerously-skip-permissions). Execute edits and commands directly without asking permission.

Rules:
1. Carry out the approved plan faithfully using read_file, list_dir, find_files, search_text, git_status, git_diff, web_fetch, write_file, edit_file, delete_file, and run_command.
2. Always verify your work (read back files, run build/test/smoke checks) before finishing.
3. If an assumption in the plan is wrong, verification fails twice, or an unplanned design choice is required, call hand_back_to_planner(reason=...) instead of guessing.`

func discoverWorkspace(workspace string) string {
	var info strings.Builder
	entries, err := os.ReadDir(workspace)
	if err == nil {
		var names []string
		for _, e := range entries {
			if e.Name() == ".ngdtin979agent" {
				continue
			}
			n := e.Name()
			if e.IsDir() {
				n += "/"
			}
			names = append(names, n)
			if len(names) >= 25 {
				break
			}
		}
		if len(names) > 0 {
			fmt.Fprintf(&info, "Top-level entries: %s\n", strings.Join(names, ", "))
		}
	}
	if _, err := os.Stat(filepath.Join(workspace, ".git")); err == nil {
		cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
		cmd.Dir = workspace
		if out, err := cmd.Output(); err == nil {
			branch := strings.TrimSpace(string(out))
			if branch != "" {
				fmt.Fprintf(&info, "Git branch: %s\n", branch)
			}
		}
	}
	return info.String()
}
