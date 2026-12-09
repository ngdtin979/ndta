// ngdtin979agent is an autonomous Orchestrator and Swarm coding CLI powered by Bansos.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ngdtin979/ngdtin979agent/internal/config"
	"github.com/ngdtin979/ngdtin979agent/internal/dashboard"
	"github.com/ngdtin979/ngdtin979agent/internal/llm"
	"github.com/ngdtin979/ngdtin979agent/internal/orchestrator"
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
	flag.StringVar(&promptFlag, "p", "", "Run a single prompt or /swarm command headlessly and exit.")
	flag.BoolVar(&showVersion, "version", false, "Print version information and exit.")
	flag.BoolVar(&showVersion, "v", false, "Print version information and exit.")
	flag.Parse()

	if showVersion {
		fmt.Printf("ngdtin979agent %s (commit=%s built=%s)\n", version, commit, buildDate)
		return 0
	}

	rootCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		cancel()
		proc.KillAll()
		fmt.Fprintln(os.Stderr, "\n[ngdtin979agent] terminated.")
		os.Exit(130)
	}()

	cfg, err := config.Load()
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
	dashSrv := dashboard.NewServer(swEngine)
	defer dashSrv.Stop(context.Background())

	if strings.TrimSpace(promptFlag) != "" {
		if err := dispatchInput(rootCtx, strings.TrimSpace(promptFlag), orch, swEngine, dashSrv, false); err != nil {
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
			if err := dispatchInput(rootCtx, joined, orch, swEngine, dashSrv, false); err != nil {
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

	reader := bufio.NewReader(os.Stdin)
	for {
		if rootCtx.Err() != nil {
			return 130
		}
		fmt.Print("\nngdtin979agent> ")
		line, readErr := reader.ReadString('\n')
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			if err := dispatchInput(rootCtx, trimmed, orch, swEngine, dashSrv, isInteractiveTTY()); err != nil {
				if errors.Is(err, context.Canceled) {
					return 130
				}
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			}
		}
		if readErr != nil {
			return 0
		}
	}
}

func dispatchInput(
	ctx context.Context,
	input string,
	orch *orchestrator.Session,
	swEngine *swarm.Engine,
	dashSrv *dashboard.Server,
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
			url, err := dashSrv.Start()
			if err != nil {
				return fmt.Errorf("start dashboard server: %w", err)
			}
			dashboard.ShowTerminalDashboard(ctx, swEngine, url, os.Stdin, os.Stdout, interactive)
			return nil

		default:
			fmt.Println("Only /swarm and /swarm-dashboard are available (Ctrl+C to exit).")
			return nil
		}
	}

	_, err := orch.RunTurn(ctx, input)
	return err
}

func printBanner(cwd string) {
	fmt.Printf("ngdtin979agent %s (%s)\n", version, commit)
	fmt.Printf("Orchestrator: %s (Planner) -> %s (Executor)\n", config.PlannerModel, config.ExecutorModel)
	fmt.Println("Mode        : FULL AUTO (--dangerously-skip-permissions)")
	fmt.Printf("Workspace   : %s\n", cwd)
	fmt.Println("Commands    : /swarm <goal> | /swarm-dashboard | Ctrl+C to exit")
}

func isInteractiveTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
