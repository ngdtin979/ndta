package dashboard

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/swarm"
)

// ShowTerminalDashboard renders the live ANSI Swarm Mission Control HUD and web URL.
func ShowTerminalDashboard(
	ctx context.Context,
	engine *swarm.Engine,
	webURL string,
	in io.Reader,
	out io.Writer,
	interactive bool,
) {
	if out == nil {
		out = os.Stdout
	}
	render := func() {
		snap, err := engine.CurrentSnapshot()
		if err != nil {
			fmt.Fprintf(out, "\n=== SWARM DASHBOARD ===\nWeb UI: %s\nNo swarm runs recorded in %s yet.\nRun: /swarm <goal>\n", webURL, engine.Workspace)
			return
		}
		printHUD(out, snap, webURL)
	}

	if !interactive {
		render()
		return
	}

	enterCh := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Scan()
		select {
		case enterCh <- struct{}{}:
		default:
		}
	}()

	var sub <-chan struct{}
	if store := engine.ActiveStore(); store != nil {
		var unsub func()
		sub, unsub = store.Subscribe()
		defer unsub()
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	fmt.Fprint(out, "\033[2J\033[H")
	render()
	fmt.Fprintln(out, "\n[Press Enter to return to prompt | Ctrl+C to exit]")

	for {
		select {
		case <-ctx.Done():
			return
		case <-enterCh:
			return
		case _, ok := <-sub:
			if !ok {
				sub = nil
			}
			fmt.Fprint(out, "\033[2J\033[H")
			render()
			fmt.Fprintln(out, "\n[Press Enter to return to prompt | Ctrl+C to exit]")
		case <-ticker.C:
			fmt.Fprint(out, "\033[2J\033[H")
			render()
			fmt.Fprintln(out, "\n[Press Enter to return to prompt | Ctrl+C to exit]")
		}
	}
}

func printHUD(out io.Writer, st swarm.RunState, webURL string) {
	done := 0
	for _, t := range st.Tasks {
		if t.Status == swarm.TaskDone {
			done++
		}
	}
	bar := progressBar(done, len(st.Tasks), 24)

	fmt.Fprintln(out, "==================== SWARM DASHBOARD ====================")
	fmt.Fprintf(out, "Web UI  : %s\n", webURL)
	fmt.Fprintf(out, "Run ID  : %s | Status: %s\n", st.RunID, strings.ToUpper(string(st.Status)))
	fmt.Fprintf(out, "Goal    : %s\n", st.Goal)
	fmt.Fprintf(out, "Progress: %s %d/%d tasks | Tokens: %d (%d req)\n", bar, done, len(st.Tasks), st.TotalTokens, st.Requests)

	fmt.Fprintln(out, "\n--- Workers (claude-sonnet-5-5) ---")
	if len(st.Workers) == 0 {
		fmt.Fprintln(out, "(none)")
	} else {
		names := make([]string, 0, len(st.Workers))
		for k := range st.Workers {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			w := st.Workers[name]
			tool := w.CurrentTool
			if tool == "" {
				tool = "idle"
			}
			fmt.Fprintf(out, "  %-14s %-8s task=%-6s tool=%-12s tok=%d\n", w.Name, w.Status, w.TaskID, tool, w.Tokens)
		}
	}

	fmt.Fprintln(out, "\n--- Task DAG ---")
	for _, t := range st.Tasks {
		deps := "-"
		if len(t.DependsOn) > 0 {
			deps = strings.Join(t.DependsOn, ",")
		}
		fmt.Fprintf(out, "  %-6s [%-7s] %-12s deps=%-10s %s\n", t.ID, t.Status, t.Worker, deps, t.Title)
	}

	fmt.Fprintln(out, "\n--- Files Changed ---")
	if len(st.FilesChanged) == 0 {
		fmt.Fprintln(out, "  (none)")
	} else {
		for _, f := range st.FilesChanged {
			fmt.Fprintf(out, "  • %s\n", f)
		}
	}

	fmt.Fprintln(out, "\n--- Recent Board Messages ---")
	start := 0
	if len(st.Board) > 6 {
		start = len(st.Board) - 6
	}
	if len(st.Board) == 0 {
		fmt.Fprintln(out, "  (none)")
	} else {
		for _, p := range st.Board[start:] {
			fmt.Fprintf(out, "  [#%d @%s] %s\n", p.Seq, p.Author, p.Message)
		}
	}
	fmt.Fprintln(out, "=========================================================")
}

func progressBar(done, total, width int) string {
	if total <= 0 {
		return "[" + strings.Repeat("-", width) + "]"
	}
	filled := (done * width) / total
	if filled > width {
		filled = width
	}
	return "[" + strings.Repeat("#", filled) + strings.Repeat("-", width-filled) + "]"
}
