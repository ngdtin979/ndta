package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/proc"
)

const maxCmdBytes = 24 * 1024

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
	timeoutSec := intArg(args, "timeout", 90)
	if timeoutSec < 1 {
		timeoutSec = 90
	}

	bin, shellArgs := findShell(command)
	return runProcess(ctx, workspace, bin, shellArgs, time.Duration(timeoutSec)*time.Second)
}

func execGitStatus(ctx context.Context, workspace string, args map[string]any) string {
	cmdArgs := []string{"status", "--short", "--branch"}
	if p := strings.TrimSpace(strArg(args, "path")); p != "" {
		cmdArgs = append(cmdArgs, "--", p)
	}
	return runProcess(ctx, workspace, "git", cmdArgs, 20*time.Second)
}

func execGitDiff(ctx context.Context, workspace string, args map[string]any) string {
	cmdArgs := []string{"diff"}
	if boolArg(args, "staged") {
		cmdArgs = append(cmdArgs, "--cached")
	}
	if p := strings.TrimSpace(strArg(args, "path")); p != "" {
		cmdArgs = append(cmdArgs, "--", p)
	}
	return runProcess(ctx, workspace, "git", cmdArgs, 20*time.Second)
}

func runProcess(ctx context.Context, workspace, bin string, argv []string, timeout time.Duration) string {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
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
	if len(out) > maxCmdBytes {
		out = out[:maxCmdBytes] + "\n... (truncated)"
	}
	return strings.TrimSpace(out)
}
