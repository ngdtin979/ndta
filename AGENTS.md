# Agent instructions

## Toolchain and verification

- This is a single Go module (`go.mod`) requiring Go 1.24; there are no third-party module dependencies.
- Format changed Go files with `gofmt -w <files>`, then run `go vet ./...` and `go test ./...`.
- Before release-oriented changes, also run `go test -race ./...`; CI uses this exact race-test command.
- Focused tests use normal Go selectors, for example: `go test ./internal/config -run TestLoadMissingKeyErrorsCleanly -v`.
- CI cross-compiles with `CGO_ENABLED=0` for `linux/arm64`, `linux/amd64`, `darwin/arm64`, and `windows/amd64`; preserve cross-platform build tags and avoid Unix-only code outside platform files.

## Runtime and configuration

- The CLI is cloud-only and must run as root on Unix (`sudo`); `--version` is the only path that intentionally runs before the root check.
- Runtime credentials are entered after selecting the XPiki Anthropic provider and held only in memory; do not persist API keys. The endpoint may be configured from `NGDTIN979_CONFIG` or native OpenCode config.
- Use the repository's XPiki defaults (`https://api.xpiki.com/v1`, planner `claude-opus-5-5`, executor `claude-sonnet-5-5`) rather than adding legacy `BANSOS_*` or `NGDTIN979_API_KEY` fallbacks.
- Preserve the runtime provider selection and ephemeral API-key prompt when documenting or testing the installed binary.

## Architecture

- `cmd/ngdtin979agent` is the CLI entrypoint: privilege check, signal cancellation, config loading, interactive prompt, and slash-command dispatch.
- `internal/orchestrator` implements the single Planner -> Executor conversation loop; `internal/swarm` implements Coordinator -> parallel Executor workers -> Verifier with JSONL state under `.ngdtin979agent/`.
- `internal/llm` is the OpenAI-compatible streaming client and rate limiter; tests use local `httptest` servers, so ordinary unit tests do not require XPiki credentials.
- `internal/tools` owns unrestricted full-auto file/command operations, path locking, and change tracking. Keep tool permissions role-specific.
- The runtime has no workspace sandbox mode: relative paths resolve from the launch directory, while absolute paths, parent paths, and symlink targets are permitted only because the mandatory dangerous full-auto contract explicitly accepts that risk.
- `internal/dashboard` is terminal HUD only. Do not reintroduce an HTTP listener, SSE endpoint, browser runtime, or embedded web dashboard; the server type is compatibility-only and `Start` must remain disabled.
- Swarm worker parallelism is derived from `runtime.GOMAXPROCS(0)` without an application-level worker cap; task count is accepted as supplied by the model.

## Operational gotchas

- `/swarm-dashboard` renders the terminal HUD; it is not a web URL. `/swarm <goal>` is the swarm entrypoint, while ordinary input uses the orchestrator.
- Ctrl+C/SIGTERM cancels the root context, kills tracked child process groups through `internal/proc`, and should preserve exit status 130.
- Do not put API keys in `config.example.json`, GitHub Actions `-ldflags`, release artifacts, or test fixtures. The release workflow must build without a secret.
- Generated/build output belongs in ignored `dist/` or `.ngdtin979agent/`; do not commit those directories.
