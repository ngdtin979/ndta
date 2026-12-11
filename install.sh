#!/usr/bin/env bash
set -euo pipefail
REPO="${NGDTIN979_REPO:-ngdtin979/ngdtin979agent}"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"
BASE_URL="https://github.com/${REPO}/releases/download/latest"

if [[ "$(uname -s)" != "Linux" || "$(uname -m)" != "x86_64" ]]; then
  echo "This native release currently supports Linux x86_64 only." >&2
  exit 1
fi
if [[ "${EUID}" -ne 0 && "${INSTALL_DIR}" == "/usr/local/bin" ]]; then
  echo "Run as root: curl -fsSL https://raw.githubusercontent.com/${REPO}/main/install.sh | sudo bash" >&2
  exit 1
fi

ASSET="ngdtin979agent-linux-amd64"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

echo "Downloading native C++ release from ${BASE_URL}..."
curl --fail --location --silent --show-error --retry 3 "${BASE_URL}/${ASSET}" -o "${TMP_DIR}/${ASSET}"
curl --fail --location --silent --show-error --retry 3 "${BASE_URL}/SHA256SUMS.txt" -o "${TMP_DIR}/SHA256SUMS.txt"
(
  cd "${TMP_DIR}"
  sha256sum -c SHA256SUMS.txt
)

mkdir -p "${INSTALL_DIR}"
install -m 0755 "${TMP_DIR}/${ASSET}" "${INSTALL_DIR}/ngdtin979agent"
echo "Installed native C++ agent to ${INSTALL_DIR}/ngdtin979agent"
"${INSTALL_DIR}/ngdtin979agent" --version
