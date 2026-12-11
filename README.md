# ngdtin979agent

Native C++20 cloud coding agent for XPiki Anthropic. The repository is public-source and releases are built only by GitHub Actions. VPS machines do not need a compiler or source checkout: `install.sh` downloads the published release binary and verifies its SHA256 checksum.

## Install on a VPS

```bash
curl -fsSL https://raw.githubusercontent.com/ngdtin979/ngdtin979agent/main/install.sh | sudo bash
```

The installer downloads only the published `ndta-linux-amd64` release binary and verifies its SHA256 checksum. It does not build locally.

## Run

```bash
sudo ndta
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
