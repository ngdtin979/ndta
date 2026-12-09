package swarm

import (
	"os"
	"os/exec"
	"path/filepath"
)

// IsGitRepo reports whether workspace has a .git directory or file.
func IsGitRepo(workspace string) bool {
	_, err := os.Stat(filepath.Join(workspace, ".git"))
	return err == nil
}

// CreateWorktree provisions an isolated git worktree under .ngdtin979agent/worktrees.
func CreateWorktree(workspace, name, branch string) (string, error) {
	wtDir := filepath.Join(workspace, ".ngdtin979agent", "worktrees", name)
	if err := os.MkdirAll(filepath.Dir(wtDir), 0o755); err != nil {
		return "", err
	}
	cmd := exec.Command("git", "worktree", "add", "-b", branch, wtDir)
	cmd.Dir = workspace
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return wtDir, nil
}

// RemoveWorktree cleans up an isolated git worktree.
func RemoveWorktree(workspace, wtDir string) {
	cmd := exec.Command("git", "worktree", "remove", "--force", wtDir)
	cmd.Dir = workspace
	_ = cmd.Run()
}
