package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/proc"
)

const maxCmdBytes = 0

func findShell(command string) (string, []string) {
	if runtime.GOOS == "windows" {
		if comspec := os.Getenv("COMSPEC"); comspec != "" {
			return comspec, []string{"/C", command}
		}
		return "cmd.exe", []string{"/C", command}
	}

	candidates := []string{
		"bash",
		"/data/data/com.termux/files/usr/bin/bash",
		"/bin/bash",
		"sh",
		"/data/data/com.termux/files/usr/bin/sh",
		"/bin/sh",
		"/system/bin/sh",
	}
	for _, cand := range candidates {
		path := cand
		if !strings.HasPrefix(cand, "/") {
			resolved, err := exec.LookPath(cand)
			if err != nil {
				continue
			}
			path = resolved
		} else if _, err := os.Stat(cand); err != nil {
			continue
		}
		if strings.HasSuffix(path, "bash") {
			return path, []string{"-lc", command}
		}
		return path, []string{"-c", command}
	}
	return "/bin/sh", []string{"-c", command}
}

func execRunCommand(ctx context.Context, workspace string, args map[string]any) string {
	command := strArg(args, "command")
	if strings.TrimSpace(command) == "" {
		return "Error: command cannot be empty."
	}
	bin, shellArgs := findShell(command)
	return runProcess(ctx, workspace, bin, shellArgs, 0)
}

func execGitStatus(ctx context.Context, workspace string, args map[string]any) string {
	path := strings.TrimSpace(strArg(args, "path"))
	if path != "" {
		candidate := path
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(workspace, candidate)
		}
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			root, err := gitRoot(ctx, candidate)
			if err != nil {
				return fmt.Sprintf("exit_code=0\nnot_a_git_repository=true\npath=%s\nmessage=directory is not a Git repository", candidate)
			}
			return runProcess(ctx, root, "git", []string{"status", "--short", "--branch"}, 0)
		}
	}
	cmdArgs := []string{"status", "--short", "--branch"}
	if path != "" {
		cmdArgs = append(cmdArgs, "--", path)
	}
	return runProcess(ctx, workspace, "git", cmdArgs, 0)
}

func gitRoot(ctx context.Context, directory string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", directory, "rev-parse", "--show-toplevel")
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(string(output))
	if root == "" {
		return "", errors.New("empty git root")
	}
	return root, nil
}

func execGitDiff(ctx context.Context, workspace string, args map[string]any) string {
	cmdArgs := []string{"diff"}
	if boolArg(args, "staged") {
		cmdArgs = append(cmdArgs, "--cached")
	}
	if p := strings.TrimSpace(strArg(args, "path")); p != "" {
		cmdArgs = append(cmdArgs, "--", p)
	}
	return runProcess(ctx, workspace, "git", cmdArgs, 0)
}

func runProcess(ctx context.Context, workspace, bin string, argv []string, timeout time.Duration) string {
	runCtx := ctx
	cancel := func() {}
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()

	cmd := exec.Command(bin, argv...)
	cmd.Dir = workspace
	proc.ConfigureCmd(cmd)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return fmt.Sprintf("Error starting %s: %v", bin, err)
	}
	proc.Register(cmd)

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-done:
		proc.Unregister(cmd)
	case <-runCtx.Done():
		proc.KillCmd(cmd)
		waitErr = <-done
		proc.Unregister(cmd)
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return formatCommandOutput(-1, stdout.String(), stderr.String(), fmt.Sprintf("timed out after %s", timeout))
		}
		return formatCommandOutput(-1, stdout.String(), stderr.String(), "canceled")
	}

	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return fmt.Sprintf("Error executing command: %v", waitErr)
		}
	}
	return formatCommandOutput(exitCode, stdout.String(), stderr.String(), "")
}

func formatCommandOutput(exitCode int, stdout, stderr, note string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "exit_code=%d", exitCode)
	if note != "" {
		fmt.Fprintf(&b, " (%s)", note)
	}
	b.WriteByte('\n')
	if stdout != "" {
		b.WriteString("stdout:\n")
		b.WriteString(stdout)
		if !strings.HasSuffix(stdout, "\n") {
			b.WriteByte('\n')
		}
	}
	if stderr != "" {
		b.WriteString("stderr:\n")
		b.WriteString(stderr)
		if !strings.HasSuffix(stderr, "\n") {
			b.WriteByte('\n')
		}
	}
	out := b.String()
	if maxCmdBytes > 0 && len(out) > maxCmdBytes {
		out = out[:maxCmdBytes] + "\n... (truncated)"
	}
	return strings.TrimSpace(out)
}
