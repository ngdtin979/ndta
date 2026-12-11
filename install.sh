#!/usr/bin/env bash
set -euo pipefail
REPO="${NGDTIN979_REPO:-ngdtin979/ngdtin979agent}"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"
if [[ "$(uname -s)" != "Linux" || "$(uname -m)" != "x86_64" ]]; then
  echo "This native release currently supports Linux x86_64 only." >&2
  exit 1
fi
ASSET=ngdtin979agent-linux-amd64
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT
echo "Downloading native C++ release..."
gh release download latest --repo "${REPO}" --dir "${TMP_DIR}" -p "${ASSET}" -p SHA256SUMS.txt
(cd "${TMP_DIR}" && sha256sum -c SHA256SUMS.txt)
install -m 0755 "${TMP_DIR}/${ASSET}" "${INSTALL_DIR}/ngdtin979agent"
echo "Installed native C++ agent to ${INSTALL_DIR}/ngdtin979agent"
"${INSTALL_DIR}/ngdtin979agent" --version
