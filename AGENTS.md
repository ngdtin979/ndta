# Agent instructions

This repository is a native C++20 project. Build with CMake and Ninja:

```bash
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release
cmake --build build -j$(nproc)
./build/ngdtin979agent-cpp --version
```

Do not reintroduce Go source, Go modules, or a Go workflow. Keep API keys ephemeral and never commit secrets. The agent is cloud-only, requires root on Unix, and unrestricted full-auto mode is built into the runtime; `--dangerously-skip-permissions` is accepted only for backward compatibility.
