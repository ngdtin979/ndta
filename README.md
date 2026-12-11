# ngdtin979agent

Autonomous dual-model **Orchestrator** & **Swarm** coding CLI harness built in pure zero-dependency Go and powered by **XPiki** (`https://api.xpiki.com/v1`).

## Key Design

- **Single fixed Orchestrator architecture**:
  - **Planner / Swarm Coordinator / Verifier**: `claude-opus-5-5`
  - **Executor / Swarm Workers**: `claude-sonnet-5-5`
- **Unlimited application mode:** no client-side RPM limiter, task/worker/step/replan cap, token cap, workspace path sandbox, output-size cap, or operation timeout is imposed. The OS, XPiki, network, and explicit Ctrl+C/context cancellation remain effective.
- **Strictly 2 Slash Commands**:
  - `/swarm <goal>` — decomposes the goal into an unrestricted parallel task DAG of `claude-sonnet-5-5` workers and runs `claude-opus-5-5` verification.
  - `/swarm-dashboard` — opens the live terminal HUD.
- **Instant `Ctrl+C` Termination**: immediately cancels context, kills spawned child process groups (`-pgid` on Unix), and exits cleanly with status `130`.
- **Cloud Compiled**: tested (`go vet`, `go test -race`) and cross-compiled (`linux/arm64`, `linux/amd64`, `darwin/arm64`, `windows/amd64`) via GitHub Actions.

## Runtime contract

- **Privileged execution is mandatory:** run the binary with `sudo`; this is enforced before startup. `--version` is the only command that does not require sudo or full-auto acknowledgement.
- **Full-auto acknowledgement is mandatory:** every non-version invocation must include `--dangerously-skip-permissions`.
- **CLI-only:** `/swarm-dashboard` is a terminal HUD only. No localhost HTTP listener, embedded HTML, SSE endpoint, or browser dashboard is started.
- **Cloud-only:** no local model backend is supported. The selected provider uses XPiki's OpenAI-compatible API.
- **Persistent conversation threads:** sessions are saved under `.ngdtin979agent/threads/`; resume one with `--resume <thread-id-or-json-path>`. Full thread history is retained on disk, while oversized request context is compacted automatically before model calls.
- **Provider selection at startup:** the CLI currently offers `XPiki Anthropic` and asks for the API key at runtime. The key is held in memory only and is not saved to the thread or config.

## Quickstart

1. Install from GitHub Release:
   ```bash
   bash install.sh
   ```
2. Run as root; choose `XPiki Anthropic` and enter the key when prompted:
   ```bash
   sudo ngdtin979agent --dangerously-skip-permissions
   ```
   The key is never written to disk. Resume a thread with:
   ```bash
   sudo ngdtin979agent --dangerously-skip-permissions --resume thread-...
   ```


See [ROADMAP.md](./ROADMAP.md) for the multi-phase evolution roadmap.
