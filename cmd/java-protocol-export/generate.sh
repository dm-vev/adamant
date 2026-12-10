#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"
export PATH="/usr/local/go/bin:$PATH"
./cmd/java-protocol-export/run.sh | go run ./cmd/java-protocol-export -input /dev/stdin -out protocol/java/internal/javadata
