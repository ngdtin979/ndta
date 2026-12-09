# ngdtin979agent

Autonomous dual-model **Orchestrator** & **Swarm** coding CLI harness built in pure zero-dependency Go and powered by **Bansos** (`https://bansos.gratis/v1`).

## Key Design

- **Single fixed Orchestrator architecture**:
  - **Planner / Swarm Coordinator / Verifier**: `claude-fable-5.2`
  - **Executor / Swarm Workers**: `gpt-6.2-astra`
- **Always Full-Auto (`--dangerously-skip-permissions`)**: zero interactive confirmation prompts for file writes, edits, deletions, git inspection, or shell commands.
- **Strictly 2 Slash Commands**:
  - `/swarm <goal>` — decomposes the goal into a parallel task DAG, executes up to 3 concurrent `gpt-6.2-astra` workers coordinated over a persistent JSONL message board, and runs `claude-fable-5.2` verification.
  - `/swarm-dashboard` — opens the live terminal HUD and embedded localhost Mission Control web dashboard (`/events` SSE + `/api/state`).
- **Instant `Ctrl+C` Termination**: immediately cancels context, kills spawned child process groups (`-pgid` on Unix), and exits cleanly with status `130`.
- **Cloud Compiled**: tested (`go vet`, `go test -race`) and cross-compiled (`linux/arm64`, `linux/amd64`, `darwin/arm64`, `windows/amd64`) via GitHub Actions.

## Quickstart

1. Save your Bansos API key outside the repo at `~/.config/ngdtin979agent/config.json` (`chmod 600`):
   ```json
   {
     "base_url": "https://bansos.gratis/v1",
     "api_key": "sk-YOUR_BANSOS_API_KEY"
   }
   ```
2. Install from GitHub Release:
   ```bash
   bash install.sh
   ```
3. Run inside any project directory:
   ```bash
   cd /path/to/your/project
   ngdtin979agent
   ```

See [ROADMAP.md](./ROADMAP.md) for the multi-phase evolution roadmap.
