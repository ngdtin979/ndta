# ngdtin979agent Roadmap

## v1.0 — Core Orchestrator, Parallel Swarm & Terminal HUD (Current)
- Zero-dependency static Go binary cross-compiled in the cloud (`linux-arm64`, `linux-amd64`, `darwin-arm64`, `windows-amd64`).
- Fixed dual-model Orchestrator (`claude-opus-5-5` Planner <-> `claude-sonnet-5-5` Executor) with workspace auto-discovery, context compaction, and automatic replanning.
- Full-auto workspace toolbelt (`read_file`, `list_dir`, `find_files`, `search_text`, `git_status`, `git_diff`, `web_fetch`, atomic `write_file`/`edit_file`/`delete_file`, `run_command` with process-group tracking).
- Parallel DAG Swarm Engine (`/swarm`) with shared persistent JSONL message board, per-path mutex locking, transient failure retries, and automated Verifier gate + fix loop.
- Live ANSI Terminal HUD (`/swarm-dashboard`); the runtime is CLI-only with no embedded web dashboard.
- Termux & proot-resilient DNS/TLS transport + shared 18 RPM rate limiter.

## v1.5 — Worktree Isolation, Semantic Index & Repo Intelligence
- Optional per-worker `git worktree` sandboxing with automatic 3-way merge and conflict escalation to Coordinator.
- Fast AST/symbol indexer for Go, Python, JS/TS, Rust, and C/C++ to minimize prompt token overhead on large codebases.
- Diff-first checkpointing & instant rollback snapshots under `.ngdtin979agent/checkpoints/`.
- Persistent cross-session project memory (`.ngdtin979agent/memory.md`) distilled from verified fixes.

## v2.0 — MCP Ecosystem, Distributed Runners & Autonomous PR Loops
- Native Model Context Protocol (MCP) stdio + Streamable HTTP client so Swarm workers can drive databases, browsers, ADB devices, and CI APIs directly.
- Headless autonomous CI/GitHub Issue -> Branch -> Swarm Build -> Test -> `gh pr create` pipeline.
- Remote cloud worker runners over encrypted gRPC/SSE for horizontal multi-machine swarms.
- Interactive replay & telemetry profiler for token cost, TTFT, and task DAG critical-path tuning.
