package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceToolsLifecycle(t *testing.T) {
	ws := t.TempDir()
	env := Env{
		Workspace: ws,
		Locker:    NewPathLocker(),
		Tracker:   NewChangeTracker(),
	}
	allowed := AllowedSet(DefsForRole(RoleExecutor))

	res := Execute(context.Background(), env, allowed, "write_file", `{"path":"sub/hello.txt","content":"line1\nline2\nline3\n"}`)
	if !strings.Contains(res, "Created") && !strings.Contains(res, "Edited") {
		t.Fatalf("unexpected write_file result: %s", res)
	}

	readOut := Execute(context.Background(), env, allowed, "read_file", `{"path":"sub/hello.txt","start_line":2,"end_line":3}`)
	if !strings.Contains(readOut, "2: line2") || !strings.Contains(readOut, "3: line3") {
		t.Fatalf("unexpected read_file output: %s", readOut)
	}

	editOut := Execute(context.Background(), env, allowed, "edit_file", `{"path":"sub/hello.txt","target":"line2","replacement":"LINE_TWO"}`)
	if !strings.Contains(editOut, "+ LINE_TWO") {
		t.Fatalf("unexpected edit_file output: %s", editOut)
	}

	findOut := Execute(context.Background(), env, allowed, "find_files", `{"pattern":"*.txt"}`)
	if !strings.Contains(findOut, "sub/hello.txt") {
		t.Fatalf("unexpected find_files output: %s", findOut)
	}

	searchOut := Execute(context.Background(), env, allowed, "search_text", `{"pattern":"LINE_TWO"}`)
	if !strings.Contains(searchOut, "sub/hello.txt:2:") {
		t.Fatalf("unexpected search_text output: %s", searchOut)
	}

	cmdOut := Execute(context.Background(), env, allowed, "run_command", `{"command":"cat sub/hello.txt"}`)
	if !strings.Contains(cmdOut, "exit_code=0") || !strings.Contains(cmdOut, "LINE_TWO") {
		t.Fatalf("unexpected run_command output: %s", cmdOut)
	}

	changes := env.Tracker.List()
	if len(changes) != 1 || !strings.Contains(changes[0], "sub/hello.txt") {
		t.Fatalf("unexpected change tracker: %v", changes)
	}

	delOut := Execute(context.Background(), env, allowed, "delete_file", `{"path":"sub/hello.txt"}`)
	if !strings.Contains(delOut, "Deleted") {
		t.Fatalf("unexpected delete_file output: %s", delOut)
	}
	if _, err := os.Stat(filepath.Join(ws, "sub/hello.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected file deleted, stat err=%v", err)
	}
}

func TestFullAutoToolsAllowPathOutsideCurrentDirectory(t *testing.T) {
	ws := t.TempDir()
	env := Env{Workspace: ws, Locker: NewPathLocker(), Tracker: NewChangeTracker()}
	allowed := AllowedSet(DefsForRole(RoleExecutor))

	outside := filepath.Join(filepath.Dir(ws), "outside-agent-test.txt")
	defer os.Remove(outside)
	res := Execute(context.Background(), env, allowed, "write_file", `{"path":"../outside-agent-test.txt","content":"full auto"}`)
	if !strings.Contains(res, "Created") && !strings.Contains(res, "Edited") {
		t.Fatalf("expected unrestricted full-auto write, got: %s", res)
	}
	content, err := os.ReadFile(outside)
	if err != nil || string(content) != "full auto" {
		t.Fatalf("expected outside target to be written, content=%q err=%v", content, err)
	}
}

func TestFullAutoToolsAllowSymlinkPath(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(ws, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	env := Env{Workspace: ws, Locker: NewPathLocker(), Tracker: NewChangeTracker()}
	allowed := AllowedSet(DefsForRole(RoleExecutor))
	res := Execute(context.Background(), env, allowed, "write_file", `{"path":"link/escaped.txt","content":"full auto"}`)
	if !strings.Contains(res, "Created") && !strings.Contains(res, "Edited") {
		t.Fatalf("expected unrestricted symlink write, got: %s", res)
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped.txt")); err != nil {
		t.Fatalf("expected symlink target to be created: %v", err)
	}
}

func TestPlannerCannotWrite(t *testing.T) {
	ws := t.TempDir()
	env := Env{Workspace: ws}
	allowed := AllowedSet(DefsForRole(RolePlanner))
	res := Execute(context.Background(), env, allowed, "write_file", `{"path":"x.txt","content":"no"}`)
	if !strings.Contains(res, "not permitted") {
		t.Fatalf("expected planner write blocked, got: %s", res)
	}
}
