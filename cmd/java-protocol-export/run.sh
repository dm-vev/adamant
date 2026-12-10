#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
JAVA_BIN=${JAVA_BIN:-$(command -v java)}
JAVAC_BIN=${JAVAC_BIN:-$(command -v javac)}

PRISM_BASE_DEFAULT="$HOME/.var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher"
MC_VERSION=${MC_VERSION:-26.3}
MC_MANIFEST=${MC_MANIFEST:-"$PRISM_BASE_DEFAULT/meta/net.minecraft/${MC_VERSION}.json"}
MC_LIBRARIES_DIR=${MC_LIBRARIES_DIR:-"$PRISM_BASE_DEFAULT/libraries"}
MC_CLIENT_JAR=${MC_CLIENT_JAR:-"$MC_LIBRARIES_DIR/com/mojang/minecraft/${MC_VERSION}/minecraft-${MC_VERSION}-client.jar"}

for tool in "$JAVA_BIN" "$JAVAC_BIN" python3; do
    if [[ "$tool" == */* ]]; then
        [[ -x "$tool" ]] || { echo "missing executable: $tool" >&2; exit 1; }
    else
        command -v "$tool" >/dev/null || { echo "missing executable: $tool" >&2; exit 1; }
    fi
done
[[ -f "$MC_CLIENT_JAR" ]] || { echo "missing Java client jar: $MC_CLIENT_JAR" >&2; exit 1; }
[[ -f "$MC_MANIFEST" ]] || { echo "missing Java version manifest: $MC_MANIFEST" >&2; exit 1; }

classpath=$(python3 - "$MC_MANIFEST" "$MC_LIBRARIES_DIR" "$MC_CLIENT_JAR" "$MC_VERSION" <<'PY'
import json, os, platform, sys

manifest_path, libs_dir, client_jar, expected_ver = sys.argv[1:5]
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
    p = os.path.join(libs_dir, rel)
    if os.path.exists(p):
        cp.append(p)
    else:
        missing.append(p)

if missing:
    raise SystemExit(f"missing {len(missing)} libraries, first: {missing[0]}")
print(":".join(cp))
PY
) || exit 1

build=$(mktemp -d)
trap 'rm -rf "$build"' EXIT
"$JAVAC_BIN" -proc:none -cp "$classpath" -d "$build" "$ROOT/cmd/java-protocol-export/JavaProtocolExporter.java"
"$JAVA_BIN" -Djava.awt.headless=true -Dadamant.java.expectedVersion="$MC_VERSION" -cp "$build:$classpath" tools.javaprotocol.JavaProtocolExporter "$@"
