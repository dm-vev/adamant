#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"
export PATH="/usr/local/go/bin:$PATH"

for spec in \
    "26.1.2 775 4790" \
    "26.2 776 4903" \
    "26.3 777 5023" \
    "26.4 778 5136" \
    "26.4.1 779 5141"
do
    read -r ver proto world <<< "$spec"
    MC_VERSION="$ver" ./cmd/java-protocol-export/run.sh | \
        go run ./cmd/java-protocol-export \
            -input - \
            -out protocol/java/internal/javadata \
            -version "$ver" \
            -protocol "$proto" \
            -world-version "$world"
done
