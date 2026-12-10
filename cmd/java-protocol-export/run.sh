#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
JAVA_BIN=${JAVA_BIN:-$(command -v java)}
JAVAC_BIN=${JAVAC_BIN:-$(command -v javac)}

PRISM_BASE_DEFAULT="$HOME/.var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher"
SCRATCH_MC_DEFAULT="/home/tikhon/.gemini/antigravity/brain/49f53dcf-5790-41bd-b4e1-eadec7a64efd/scratch/mc_jars"
MC_VERSION=${MC_VERSION:-26.3}

find_first() {
    for candidate in "$@"; do
        if [[ -n "$candidate" && -f "$candidate" ]]; then
            printf '%s\n' "$candidate"
            return 0
        fi
    done
    return 1
}

MC_MANIFEST=$(find_first \
    "${MC_MANIFEST:-}" \
    "$PRISM_BASE_DEFAULT/meta/net.minecraft/${MC_VERSION}.json" \
    "$SCRATCH_MC_DEFAULT/${MC_VERSION}.json") || {
    echo "missing Java version manifest for ${MC_VERSION}" >&2
    exit 1
}

MC_CLIENT_JAR=$(find_first \
    "${MC_CLIENT_JAR:-}" \
    "$PRISM_BASE_DEFAULT/libraries/com/mojang/minecraft/${MC_VERSION}/minecraft-${MC_VERSION}-client.jar" \
    "$SCRATCH_MC_DEFAULT/minecraft-${MC_VERSION}-client.jar") || {
    echo "missing Java client jar for ${MC_VERSION}" >&2
    exit 1
}

LIB_SEARCH_DIRS=${MC_LIBRARIES_DIR:-"$PRISM_BASE_DEFAULT/libraries:$SCRATCH_MC_DEFAULT/libraries"}

for tool in "$JAVA_BIN" "$JAVAC_BIN" python3; do
    if [[ "$tool" == */* ]]; then
        [[ -x "$tool" ]] || { echo "missing executable: $tool" >&2; exit 1; }
    else
        command -v "$tool" >/dev/null || { echo "missing executable: $tool" >&2; exit 1; }
    fi
done

classpath=$(python3 - "$MC_MANIFEST" "$LIB_SEARCH_DIRS" "$MC_CLIENT_JAR" "$MC_VERSION" <<'PY'
import json, os, platform, sys

manifest_path, libs_dirs_raw, client_jar, expected_ver = sys.argv[1:5]
libs_dirs = [d for d in libs_dirs_raw.split(":") if d]
with open(manifest_path, "r", encoding="utf-8") as f:
    manifest = json.load(f)

uid = manifest.get("version") or manifest.get("id")
if uid != expected_ver:
    raise SystemExit(f"expected Java {expected_ver} manifest, got {uid}")

arch = platform.machine().lower()
skip_arch = "aarch_64" if arch in ("x86_64", "amd64") else "x86_64"

cp = [client_jar]
missing = []
for lib in manifest.get("libraries", []):
    rules = lib.get("rules", [])
    allow = not rules
    for r in rules:
        osname = r.get("os", {}).get("name")
        if r.get("action") == "allow" and (osname is None or osname == "linux"):
            allow = True
        elif r.get("action") == "disallow" and osname == "linux":
            allow = False
    if not allow:
        continue
    name = lib.get("name", "")
    parts = name.split(":")
    if len(parts) >= 4 and skip_arch in parts[3]:
        continue
    dl = lib.get("downloads", {})
    rel = dl.get("artifact", {}).get("path")
    if rel is None and len(parts) >= 3:
        grp = parts[0].replace(".", "/")
        art, ver = parts[1], parts[2]
        jar_name = f"{art}-{ver}-{parts[3]}.jar" if len(parts) >= 4 else f"{art}-{ver}.jar"
        rel = os.path.join(grp, art, ver, jar_name)
    if rel is None:
        continue
    found = None
    for d in libs_dirs:
        p = os.path.join(d, rel)
        if os.path.exists(p):
            found = p
            break
    if found:
        cp.append(found)
    else:
        missing.append(rel)

if missing:
    raise SystemExit(f"missing {len(missing)} libraries, first: {missing[0]}")
print(":".join(cp))
PY
) || exit 1

build=$(mktemp -d)
trap 'rm -rf "$build"' EXIT
"$JAVAC_BIN" -proc:none -cp "$classpath" -d "$build" "$ROOT/cmd/java-protocol-export/JavaProtocolExporter.java"
"$JAVA_BIN" -Djava.awt.headless=true -Dadamant.java.expectedVersion="$MC_VERSION" -cp "$build:$classpath" tools.javaprotocol.JavaProtocolExporter "$@"
