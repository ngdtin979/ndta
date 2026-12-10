# ngdtin979agent

Autonomous dual-model **Orchestrator** & **Swarm** coding CLI harness built in pure zero-dependency Go and powered by **XPiki** (`https://api.xpiki.com/v1`).

## Key Design

- **Single fixed Orchestrator architecture**:
  - **Planner / Swarm Coordinator / Verifier**: `claude-opus-5-5`
  - **Executor / Swarm Workers**: `claude-sonnet-5-5`
- **Always Full-Auto (`--dangerously-skip-permissions`)**: zero interactive confirmation prompts for file writes, edits, deletions, git inspection, or shell commands.
- **Strictly 2 Slash Commands**:
  - `/swarm <goal>` — decomposes the goal into a parallel task DAG, executes up to 3 concurrent `claude-sonnet-5-5` workers coordinated over a persistent JSONL message board, and runs `claude-opus-5-5` verification.
  - `/swarm-dashboard` — opens the live terminal HUD and embedded localhost Mission Control web dashboard (`/events` SSE + `/api/state`).
- **Instant `Ctrl+C` Termination**: immediately cancels context, kills spawned child process groups (`-pgid` on Unix), and exits cleanly with status `130`.
- **Cloud Compiled**: tested (`go vet`, `go test -race`) and cross-compiled (`linux/arm64`, `linux/amd64`, `darwin/arm64`, `windows/amd64`) via GitHub Actions.

## Quickstart

1. Install from GitHub Release (the cloud build embeds the XPiki endpoint & key via the `BANSOS_API_KEY` GitHub Actions secret, so **zero local config files are required**):
   ```bash
   bash install.sh
   ```
   *(Optional: override with `XPIKI_API_KEY` / `XPIKI_BASE_URL` (legacy `BANSOS_*` names also work) or `~/.config/ngdtin979agent/config.json`.)*
2. Run inside any project directory:
   ```bash
   cd /path/to/your/project
   ngdtin979agent
   ```

See [ROADMAP.md](./ROADMAP.md) for the multi-phase evolution roadmap.
