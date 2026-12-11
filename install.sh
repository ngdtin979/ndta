#!/usr/bin/env bash
set -euo pipefail
REPO="${NDTA_REPO:-ngdtin979/ndta}"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"
BASE_URL="https://github.com/${REPO}/releases/download/latest"

if [[ "$(uname -s)" != "Linux" || "$(uname -m)" != "x86_64" ]]; then
  echo "Bản phát hành native hiện chỉ hỗ trợ Linux x86_64." >&2
  exit 1
fi
if [[ "${EUID}" -ne 0 && "${INSTALL_DIR}" == "/usr/local/bin" ]]; then
  echo "Chạy với quyền root: curl -fsSL https://raw.githubusercontent.com/${REPO}/main/install.sh | sudo bash" >&2
  exit 1
fi

CACHE_BUST="?v=$(date +%s)"
ASSET="ndta-linux-amd64"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

echo "Đang tải bản phát hành native C++ từ ${BASE_URL}..."
curl --fail --location --silent --show-error --retry 3 "${BASE_URL}/${ASSET}${CACHE_BUST}" -o "${TMP_DIR}/${ASSET}"
curl --fail --location --silent --show-error --retry 3 "${BASE_URL}/SHA256SUMS.txt${CACHE_BUST}" -o "${TMP_DIR}/SHA256SUMS.txt"
(
  cd "${TMP_DIR}"
  sha256sum -c SHA256SUMS.txt
)

mkdir -p "${INSTALL_DIR}"
install -m 0755 "${TMP_DIR}/${ASSET}" "${INSTALL_DIR}/ndta"
echo "Đã cài agent native C++ vào ${INSTALL_DIR}/ndta"
"${INSTALL_DIR}/ndta" --version
