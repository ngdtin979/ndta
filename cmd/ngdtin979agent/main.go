// ngdtin979agent is an autonomous Orchestrator and Swarm coding CLI powered by XPiki.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/ngdtin979/ngdtin979agent/internal/config"
	"github.com/ngdtin979/ngdtin979agent/internal/dashboard"
	"github.com/ngdtin979/ngdtin979agent/internal/llm"
	"github.com/ngdtin979/ngdtin979agent/internal/orchestrator"
	"github.com/ngdtin979/ngdtin979agent/internal/privilege"
	"github.com/ngdtin979/ngdtin979agent/internal/proc"
	"github.com/ngdtin979/ngdtin979agent/internal/swarm"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func main() {
	os.Exit(run())
}

func run() int {
	var promptFlag string
	var showVersion bool
	var dangerouslySkipPermissions bool
	var resumeThread string
	flag.StringVar(&promptFlag, "p", "", "Run a single prompt or /swarm command headlessly and exit.")
	flag.StringVar(&resumeThread, "resume", "", "Resume a persisted conversation thread by ID or JSON path.")
	flag.BoolVar(&showVersion, "version", false, "Print version information and exit.")
	flag.BoolVar(&showVersion, "v", false, "Print version information and exit.")
	flag.BoolVar(&dangerouslySkipPermissions, "dangerously-skip-permissions", false, "Run in mandatory full-auto mode without permission prompts.")
	flag.Parse()

	if showVersion {
		fmt.Printf("ngdtin979agent %s (commit=%s built=%s)\n", version, commit, buildDate)
		return 0
	}

	if !dangerouslySkipPermissions {
		fmt.Fprintln(os.Stderr, "Error: --dangerously-skip-permissions is required; this agent runs full-auto with no permission prompts.")
		return 2
	}

	if err := privilege.RequireRoot(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	runtime.GOMAXPROCS(runtime.NumCPU())

	rootCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		for sig := range sigCh {
			if sig == os.Interrupt {
				proc.KillAll()
				fmt.Fprintln(os.Stderr, "\n[ngdtin979agent] Ctrl+C cancels active child commands; Ctrl+D exits.")
				continue
			}
			cancel()
			proc.KillAll()
			return
		}
	}()

	reader := bufio.NewReader(os.Stdin)
	cfg, err := selectProviderAndLoadConfig(reader)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error getting workspace directory: %v\n", err)
		return 1
	}

	client := llm.NewClient(cfg.BaseURL, cfg.APIKey, config.DefaultRPM)
	orch := orchestrator.NewSession(client, cwd, os.Stdout)
	swEngine := swarm.NewEngine(client, cwd, os.Stdout)
	threadID := orchestrator.NewThreadID()
	threadPath := orchestrator.ThreadPath(cwd, threadID)
	if strings.TrimSpace(resumeThread) != "" {
		threadPath = resolveThreadPath(cwd, resumeThread)
		loadedID, loadErr := orch.LoadThread(threadPath)
		if loadErr != nil {
			fmt.Fprintf(os.Stderr, "Error resuming thread: %v\n", loadErr)
			return 1
		}
		if loadedID != "" {
			threadID = loadedID
		}
		fmt.Printf("Resumed conversation thread %s (%d messages)\n", threadID, len(orch.History))
	}

	if strings.TrimSpace(promptFlag) != "" {
		if err := runInput(rootCtx, strings.TrimSpace(promptFlag), orch, swEngine, false, threadPath, threadID); err != nil {
			if errors.Is(err, context.Canceled) {
				return 130
			}
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		return 0
	}

	if flag.NArg() > 0 {
		joined := strings.TrimSpace(strings.Join(flag.Args(), " "))
		if joined != "" {
			if err := runInput(rootCtx, joined, orch, swEngine, false, threadPath, threadID); err != nil {
				if errors.Is(err, context.Canceled) {
					return 130
				}
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				return 1
			}
			return 0
		}
	}

	printBanner(cwd)

	for {
		if rootCtx.Err() != nil {
			return 130
		}
		fmt.Print("\nngdtin979agent › ")
		line, readErr := reader.ReadString('\n')
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			if err := runInput(rootCtx, trimmed, orch, swEngine, isInteractiveTTY(), threadPath, threadID); err != nil {
				if errors.Is(err, io.EOF) {
					return 0
				}
				if errors.Is(err, context.Canceled) {
					return 130
				}
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				fmt.Fprintln(os.Stdout, "\nBye.")
				return 0
			}
			return 1
		}
	}
}

func runInput(ctx context.Context, input string, orch *orchestrator.Session, swEngine *swarm.Engine, interactive bool, threadPath, threadID string) error {
	if err := dispatchInput(ctx, input, orch, swEngine, interactive); err != nil {
		return err
	}
	if strings.TrimSpace(input) != "/swarm-dashboard" {
		if err := orch.SaveThread(threadPath, threadID); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not save thread: %v\n", err)
		}
	}
	messages, chars, requests, tokens := orch.ContextStats()
	fmt.Printf("\n[thread=%s messages=%d context_chars=%d requests=%d tokens=%d]\n", threadID, messages, chars, requests, tokens)
	return nil
}

func resolveThreadPath(workspace, value string) string {
	if strings.ContainsRune(value, os.PathSeparator) || strings.HasSuffix(value, ".json") {
		return value
	}
	return orchestrator.ThreadPath(workspace, value)
}

func selectProviderAndLoadConfig(reader *bufio.Reader) (config.Config, error) {
	fmt.Println("\nProviders:")
	fmt.Println("  1) XPiki Anthropic (cloud)")
	fmt.Print("Select provider [1]: ")
	choice, err := reader.ReadString('\n')
	if err != nil && len(choice) == 0 {
		return config.Config{}, err
	}
	if choice = strings.TrimSpace(choice); choice == "" {
		choice = "1"
	}
	if choice != "1" {
		return config.Config{}, fmt.Errorf("unknown provider %q", choice)
	}
	fmt.Print("XPiki API key (input is not saved): ")
	key, err := reader.ReadString('\n')
	if err != nil && len(key) == 0 {
		return config.Config{}, err
	}
	return config.LoadWithAPIKey(strings.TrimSpace(key))
}

func dispatchInput(
	ctx context.Context,
	input string,
	orch *orchestrator.Session,
	swEngine *swarm.Engine,
	interactive bool,
) error {
	if strings.HasPrefix(input, "/") {
		fields := strings.Fields(input)
		cmd := fields[0]
		switch cmd {
		case "/swarm":
			goal := strings.TrimSpace(strings.TrimPrefix(input, "/swarm"))
			if goal == "" {
				fmt.Println("Usage: /swarm <goal>")
				return nil
			}
			st, err := swEngine.Run(ctx, goal)
			if err != nil {
				return err
			}
			fmt.Printf("\n[Swarm %s] Status=%s | Tasks=%d | Tokens=%d | State=%s\n",
				st.RunID, st.Status, len(st.Tasks), st.TotalTokens, swarm.SwarmBaseDir(swEngine.Workspace))
			if st.Summary != "" {
				fmt.Println(st.Summary)
			}
			return nil

		case "/swarm-dashboard":
			dashboard.ShowTerminalDashboard(ctx, swEngine, os.Stdin, os.Stdout, interactive)
			return nil

		case "/exit", "/quit":
			return io.EOF

		default:
			fmt.Println("Unknown command. Available: /swarm <goal>, /swarm-dashboard, /exit (Ctrl+D exits).")
			return nil
		}
	}

	_, err := orch.RunTurn(ctx, input)
	return err
}

func printBanner(cwd string) {
	fmt.Println("╭────────────────────────────────────────────────────────────╮")
	fmt.Printf("│ ngdtin979agent %-41s │\n", version)
	fmt.Println("│ PRIVILEGED CLI · CLOUD ONLY · DANGEROUS FULL-AUTO           │")
	fmt.Println("├────────────────────────────────────────────────────────────┤")
	fmt.Printf("│ planner  %-48s │\n", config.PlannerModel)
	fmt.Printf("│ executor %-48s │\n", config.ExecutorModel)
	fmt.Printf("│ workspace %-47s │\n", truncateBanner(cwd, 47))
	fmt.Println("│ commands  /swarm <goal> · /swarm-dashboard · /exit · Ctrl+D │")
	fmt.Println("╰────────────────────────────────────────────────────────────╯")
}

func truncateBanner(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max < 4 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func isInteractiveTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
