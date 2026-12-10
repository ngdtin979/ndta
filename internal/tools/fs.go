package tools

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	maxReadBytes     = 24 * 1024
	maxListEntries   = 200
	maxSearchMatches = 80
)

var skipDirs = map[string]bool{
	".git":            true,
	"node_modules":    true,
	"__pycache__":     true,
	".venv":           true,
	".ngdtin979agent": true,
}

func resolvePath(workspace, raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		p = "."
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(workspace, p))
}

// workspacePath resolves a tool path while keeping all filesystem operations
// inside the active workspace. This is important because agents run in
// full-auto mode and model output must not be able to escape the repository.
func workspacePath(workspace, raw string) (string, error) {
	root, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	root = filepath.Clean(root)
	target := resolvePath(root, raw)
	target, err = filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside workspace", raw)
	}

	// Prevent a symlink inside the workspace from redirecting an operation
	// outside it. For new files, validate the nearest existing parent.
	check := target
	for {
		if _, statErr := os.Lstat(check); statErr == nil {
			resolved, evalErr := filepath.EvalSymlinks(check)
			if evalErr != nil {
				return "", evalErr
			}
			resolved, evalErr = filepath.Abs(resolved)
			if evalErr != nil {
				return "", evalErr
			}
			resolvedRel, relErr := filepath.Rel(root, resolved)
			if relErr != nil || resolvedRel == ".." || strings.HasPrefix(resolvedRel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("path %q resolves outside workspace", raw)
			}
			break
		}
		parent := filepath.Dir(check)
		if parent == check {
			break
		}
		check = parent
	}
	return target, nil
}

func toolPathError(raw string, err error) string {
	return fmt.Sprintf("Error: invalid workspace path %q: %v", raw, err)
}

func execReadFile(workspace string, args map[string]any) string {
	rawPath := strArg(args, "path")
	target, pathErr := workspacePath(workspace, rawPath)
	if pathErr != nil {
		return toolPathError(rawPath, pathErr)
	}
	f, err := os.Open(target)
	if err != nil {
		return fmt.Sprintf("Error opening %s: %v", target, err)
	}
	defer f.Close()

	start := intArg(args, "start_line", 1)
	if start < 1 {
		start = 1
	}
	end := intArg(args, "end_line", start+249)
	if end < start {
		end = start
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)

	var out strings.Builder
	lineno := 0
	truncated := false
	for sc.Scan() {
		lineno++
		if lineno < start {
			continue
		}
		if lineno > end {
			truncated = true
			break
		}
		line := fmt.Sprintf("%d: %s\n", lineno, sc.Text())
		if out.Len()+len(line) > maxReadBytes {
			truncated = true
			break
		}
		out.WriteString(line)
	}
	if err := sc.Err(); err != nil {
		return fmt.Sprintf("Error reading %s: %v", target, err)
	}
	if out.Len() == 0 {
		return fmt.Sprintf("(empty or start_line %d past EOF in %s)", start, target)
	}
	if truncated {
		out.WriteString("... (truncated)\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

func execListDir(workspace string, args map[string]any) string {
	rawPath := strArg(args, "path")
	dir, pathErr := workspacePath(workspace, rawPath)
	if pathErr != nil {
		return toolPathError(rawPath, pathErr)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Sprintf("Error listing %s: %v", dir, err)
	}
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].IsDir(), entries[j].IsDir()
		if di != dj {
			return di
		}
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	var lines []string
	limit := len(entries)
	if limit > maxListEntries {
		limit = maxListEntries
	}
	for _, e := range entries[:limit] {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		lines = append(lines, name)
	}
	if len(entries) > maxListEntries {
		lines = append(lines, fmt.Sprintf("... (%d more)", len(entries)-maxListEntries))
	}
	if len(lines) == 0 {
		return "(empty directory)"
	}
	return strings.Join(lines, "\n")
}

func execFindFiles(workspace string, args map[string]any) string {
	pat := strings.TrimSpace(strArg(args, "pattern"))
	if pat == "" {
		return "Error: pattern is required."
	}
	root, pathErr := workspacePath(workspace, strArg(args, "path"))
	if pathErr != nil {
		return toolPathError(strArg(args, "path"), pathErr)
	}
	patLower := strings.ToLower(pat)

	var found []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		matched, matchErr := filepath.Match(pat, name)
		if (matchErr == nil && matched) || strings.Contains(strings.ToLower(name), patLower) {
			rel, relErr := filepath.Rel(workspace, p)
			if relErr != nil || strings.HasPrefix(rel, "..") {
				rel = p
			}
			found = append(found, filepath.ToSlash(rel))
			if len(found) >= maxListEntries {
				return fs.SkipAll
			}
		}
		return nil
	})
	if len(found) == 0 {
		return "(no matching files)"
	}
	return strings.Join(found, "\n")
}

func isBinary(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	buf := make([]byte, 1024)
	n, _ := f.Read(buf)
	return bytes.IndexByte(buf[:n], 0) >= 0
}

func execSearchText(workspace string, args map[string]any) string {
	pat := strArg(args, "pattern")
	if pat == "" {
		return "Error: pattern is required."
	}
	root, pathErr := workspacePath(workspace, strArg(args, "path"))
	if pathErr != nil {
		return toolPathError(strArg(args, "path"), pathErr)
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		re = regexp.MustCompile(regexp.QuoteMeta(pat))
	}

	var matches []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if isBinary(p) {
			return nil
		}
		f, openErr := os.Open(p)
		if openErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(workspace, p)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			rel = p
		}
		rel = filepath.ToSlash(rel)

		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 32*1024), 512*1024)
		lineno := 0
		for sc.Scan() {
			lineno++
			line := sc.Text()
			if re.MatchString(line) {
				if len(line) > 200 {
					line = line[:200]
				}
				matches = append(matches, fmt.Sprintf("%s:%d: %s", rel, lineno, line))
				if len(matches) >= maxSearchMatches {
					f.Close()
					return fs.SkipAll
				}
			}
		}
		f.Close()
		return nil
	})
	if len(matches) == 0 {
		return "(no matches)"
	}
	return strings.Join(matches, "\n")
}

func atomicWriteFile(path string, content []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ngdtin979-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func execWriteFile(env Env, args map[string]any) string {
	rawPath := strArg(args, "path")
	target, pathErr := workspacePath(env.Workspace, rawPath)
	if pathErr != nil {
		return toolPathError(rawPath, pathErr)
	}
	content := strArg(args, "content")

	unlock := env.Locker.Lock(target)
	defer unlock()

	_, statErr := os.Stat(target)
	action := "created"
	title := "Created"
	if statErr == nil {
		action = "edited"
		title = "Edited"
	}

	if err := atomicWriteFile(target, []byte(content), 0o644); err != nil {
		return fmt.Sprintf("Error writing %s: %v", target, err)
	}
	env.Tracker.Record(env.Workspace, target, action)
	return fmt.Sprintf("%s %s (%d bytes)", title, target, len(content))
}

func execEditFile(env Env, args map[string]any) string {
	rawPath := strArg(args, "path")
	targetPath, pathErr := workspacePath(env.Workspace, rawPath)
	if pathErr != nil {
		return toolPathError(rawPath, pathErr)
	}
	target := strArg(args, "target")
	replacement := strArg(args, "replacement")
	if target == "" {
		return "Error: target string cannot be empty."
	}

	unlock := env.Locker.Lock(targetPath)
	defer unlock()

	raw, err := os.ReadFile(targetPath)
	if err != nil {
		return fmt.Sprintf("Error reading %s: %v", targetPath, err)
	}
	text := string(raw)
	count := strings.Count(text, target)
	if count == 0 {
		return fmt.Sprintf("Error: target snippet not found in %s", targetPath)
	}
	if count > 1 {
		return fmt.Sprintf("Error: target snippet appears %d times in %s; include more surrounding context.", count, targetPath)
	}

	updated := strings.Replace(text, target, replacement, 1)
	if err := atomicWriteFile(targetPath, []byte(updated), 0o644); err != nil {
		return fmt.Sprintf("Error writing %s: %v", targetPath, err)
	}
	env.Tracker.Record(env.Workspace, targetPath, "edited")
	return fmt.Sprintf("Edited %s\n%s", targetPath, compactDiffPreview(target, replacement))
}

func execDeleteFile(env Env, args map[string]any) string {
	rawPath := strArg(args, "path")
	target, pathErr := workspacePath(env.Workspace, rawPath)
	if pathErr != nil {
		return toolPathError(rawPath, pathErr)
	}
	unlock := env.Locker.Lock(target)
	defer unlock()

	if err := os.Remove(target); err != nil {
		return fmt.Sprintf("Error deleting %s: %v", target, err)
	}
	env.Tracker.Record(env.Workspace, target, "deleted")
	return fmt.Sprintf("Deleted %s", target)
}

func compactDiffPreview(oldStr, newStr string) string {
	var b strings.Builder
	for _, line := range limitLines(strings.Split(oldStr, "\n"), 6) {
		b.WriteString("- " + line + "\n")
	}
	for _, line := range limitLines(strings.Split(newStr, "\n"), 6) {
		b.WriteString("+ " + line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func limitLines(lines []string, max int) []string {
	if len(lines) <= max {
		return lines
	}
	out := append([]string{}, lines[:max]...)
	out = append(out, fmt.Sprintf("... (%d more lines)", len(lines)-max))
	return out
}
