#!/usr/bin/env bash
set -euo pipefail

REPO="${NGDTIN979_REPO:-ngdtin979/ngdtin979agent}"
INSTALL_DIR="${INSTALL_DIR:-$HOME/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "${OS}/${ARCH}" in
  linux/aarch64|linux/arm64) ASSET="ngdtin979agent-linux-arm64" ;;
  linux/x86_64|linux/amd64)  ASSET="ngdtin979agent-linux-amd64" ;;
  darwin/arm64)              ASSET="ngdtin979agent-darwin-arm64" ;;
  *)
    echo "Unsupported OS/Arch: ${OS}/${ARCH}" >&2
    exit 1
    ;;
esac

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

echo "Downloading ${ASSET} from ${REPO} (release: latest)..."
gh release download latest --repo "${REPO}" --dir "${TMP_DIR}" -p "${ASSET}" -p "SHA256SUMS.txt"

(
  cd "${TMP_DIR}"
  grep "  ${ASSET}$" SHA256SUMS.txt | sha256sum -c -
)

mkdir -p "${INSTALL_DIR}"
install -m 0755 "${TMP_DIR}/${ASSET}" "${INSTALL_DIR}/ngdtin979agent"
echo "Installed to ${INSTALL_DIR}/ngdtin979agent"
"${INSTALL_DIR}/ngdtin979agent" --version
