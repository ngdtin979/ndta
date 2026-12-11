# ngdtin979agent

Native C++20 cloud coding agent for XPiki Anthropic. The repository is public-source and releases are built only by GitHub Actions. VPS machines do not need a compiler or source checkout: `install.sh` downloads the published release binary and verifies its SHA256 checksum.

## Install on a VPS

The VPS install path is the raw GitHub script:

```bash
curl -fsSL https://raw.githubusercontent.com/ngdtin979/ngdtin979agent/main/install.sh | sudo bash
```

It downloads only:

```text
https://github.com/ngdtin979/ngdtin979agent/releases/download/latest/ngdtin979agent-linux-amd64
```

No local build is performed. Build and release are handled by GitHub Actions.

## Run

```bash
sudo ngdtin979agent --dangerously-skip-permissions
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

## Release

Latest release:

https://github.com/ngdtin979/ngdtin979agent/releases/tag/latest

The current release target is Linux x86_64. GitHub Actions builds, checksums, and publishes the release. The VPS only downloads and executes the verified artifact.
