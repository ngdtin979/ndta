# ngdtin979agent

Native C++20 cloud coding agent for XPiki Anthropic. The repository is intentionally C++-only; no Go source or Go toolchain is required.

## Build

Ubuntu 22.04:

```bash
sudo apt-get update
sudo apt-get install -y cmake ninja-build g++ libcurl4-openssl-dev nlohmann-json3-dev
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release
cmake --build build -j$(nproc)
```

## Run

```bash
sudo ./build/ngdtin979agent-cpp --dangerously-skip-permissions
```

The XPiki key is entered at runtime and kept only in memory.

Commands:

```text
/swarm <goal>       Coordinator creates a task DAG and runs parallel workers
/swarm-dashboard    TUI dashboard entrypoint
/diagnostics        Runtime diagnostics
/resume <thread>    Resume a JSON thread
/exit or Ctrl+D     Exit
```

The native runtime supports Planner `claude-opus-5-5`, Executor `claude-sonnet-5-5`, unrestricted full-auto tools, persistent threads, ANSI colors, slash suggestions, and parallel swarm workers.

## Release

```bash
bash install.sh
```

The current release target is Linux x86_64 and is built on Ubuntu 22.04.
