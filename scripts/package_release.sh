#!/usr/bin/env bash
# ═════════════════════════════════════════════════════════════════════════════
# CubeX Release Packaging Script (Bundles Dual Cores + Geodata + Rules + Clean Defaults)
# Formats: Native .zip for General Releases + Clean-Room OCI/Docker Images
# ═════════════════════════════════════════════════════════════════════════════
set -e

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1], encoding="utf-8")); v=str(d.get("version","")).strip(); print(v if v.startswith("v") else "v"+v)' "$ROOT_DIR/meta.json")"
DIST_DIR="$ROOT_DIR/dist"
RELEASE_DIR="$DIST_DIR/release"
SKIP_RETENTION="${SKIP_RETENTION:-0}"

echo "📦 Starting CubeX $VERSION Complete Release Packaging (Dual-Core Embedded)..."

# 0. Mandatory Pre-Release Full-Stack Health Audit & Installer Parity Check
echo "🩺 [0/4] Executing Mandatory Full-Stack Health Audit Doctor..."
python3 "$ROOT_DIR/scripts/build_installers.py" --check
python3 "$ROOT_DIR/scripts/audit_codebase_health.py"

# 1. Clean and prepare output directories
rm -rf "$RELEASE_DIR"
mkdir -p "$RELEASE_DIR"

# 2. Build Web Frontend
echo "🔨 [1/4] Building Web Frontend..."
cd "$ROOT_DIR/web"
npm run build
python3 "$ROOT_DIR/scripts/precompress_dist.py"

# 3. Cross-compile Pure Linux Multi-Arch Binaries
echo "🔨 [2/4] Cross-compiling Multi-Arch Binaries..."
cd "$ROOT_DIR"
python3 "$ROOT_DIR/scripts/compile_linux.py"

# 4. Helper to assemble general release package (.zip format)
assemble_zip_package() {
    local target_name="$1"
    local gateway_bin="$2"
    local arch_type="$3"
    local stage_dir="$DIST_DIR/staging/$target_name"

    rm -rf "$stage_dir"
    mkdir -p "$stage_dir/bin" "$stage_dir/etc/rules" "$stage_dir/data"

    cp "$gateway_bin" "$stage_dir/bin/cubexd"
    if [ -f "$DIST_DIR/cubex-linux-$arch_type" ]; then
        cp "$DIST_DIR/cubex-linux-$arch_type" "$stage_dir/bin/cubex"
    fi
    cp "$ROOT_DIR/bin/$arch_type/mihomo" "$stage_dir/bin/mihomo"
    cp "$ROOT_DIR/bin/$arch_type/sing-box" "$stage_dir/bin/sing-box"
    chmod +x "$stage_dir/bin/"*

    # Bundle clean-room default IR, geodata, and dual-format rules
    cp -r "$ROOT_DIR/etc/rules/"* "$stage_dir/etc/rules/"
    for gf in GeoIP.dat geosite.dat; do
        [ -f "$ROOT_DIR/etc/$gf" ] && cp "$ROOT_DIR/etc/$gf" "$stage_dir/etc/$gf"
    done
    cp -r "$ROOT_DIR/packaging/defaults/data/"* "$stage_dir/data/"

    # Strict Desensitization safety check
    python3 "$ROOT_DIR/scripts/desensitize.py" "$stage_dir"

    cp "$ROOT_DIR/meta.json" "$stage_dir/"
    cp "$ROOT_DIR/install.sh" "$stage_dir/"
    cp "$ROOT_DIR/docker-compose.yml" "$stage_dir/"
    cp "$ROOT_DIR/README.md" "$stage_dir/"
    cp "$ROOT_DIR/LICENSE" "$stage_dir/"

    (cd "$stage_dir" && zip -rq "$RELEASE_DIR/$target_name.zip" .)
    rm -rf "$stage_dir"
}

echo "📦 [3/4] Packaging Linux amd64, arm64 & armv7 (.zip)..."
assemble_zip_package "CubeX-$VERSION-linux-amd64" "$DIST_DIR/cubexd-linux-amd64" "amd64"
assemble_zip_package "CubeX-$VERSION-linux-arm64" "$DIST_DIR/cubexd-linux-arm64" "arm64"
if [ -f "$ROOT_DIR/bin/armv7/mihomo" ] && [ -f "$ROOT_DIR/bin/armv7/sing-box" ] && [ -f "$DIST_DIR/cubexd-linux-armv7" ]; then
    assemble_zip_package "CubeX-$VERSION-linux-armv7" "$DIST_DIR/cubexd-linux-armv7" "armv7"
fi

echo "📦 [4/4] Packaging Unified Clean-Room OCI/Docker Images, fnOS .fpk & iStoreOS .run..."
rm -rf "$ROOT_DIR/dist-fpk"
python3 "$ROOT_DIR/scripts/build_oci.py" --arch all --format all
python3 "$ROOT_DIR/scripts/build_fnos_fpk.py"
[ -d "$ROOT_DIR/dist-fpk" ] && cp "$ROOT_DIR/dist-fpk/"*.fpk "$RELEASE_DIR/"
python3 "$ROOT_DIR/scripts/build_installers.py" --build-istoreos-run

# Copy standalone cubexd binaries
cp "$DIST_DIR/cubexd-linux-amd64" "$RELEASE_DIR/cubexd-linux-amd64"
cp "$DIST_DIR/cubexd-linux-arm64" "$RELEASE_DIR/cubexd-linux-arm64"
[ -f "$DIST_DIR/cubexd-linux-armv7" ] && cp "$DIST_DIR/cubexd-linux-armv7" "$RELEASE_DIR/cubexd-linux-armv7"

# Protect deployment scripts
python3 "$ROOT_DIR/scripts/protect_script.py"
rm -rf "$DIST_DIR/staging"

# Generate SHA256SUMS deterministically over release files only
rm -f "$RELEASE_DIR/SHA256SUMS"
(
    cd "$RELEASE_DIR"
    LC_ALL=C ls -1 | while IFS= read -r f; do
        [ -f "$f" ] || continue
        [ "$f" = "SHA256SUMS" ] && continue
        sha256sum "$f"
    done > SHA256SUMS
)
if [ -n "${CUBEX_RELEASE_ED25519_PRIVKEY:-}" ]; then
    echo "🔏 Signing SHA256SUMS with pure Go Ed25519..."
    go run "$ROOT_DIR/scripts/sign_sha256sums.go" sign -file "$RELEASE_DIR/SHA256SUMS"
fi

echo "🛡️  Executing Mandatory Post-Packaging Desensitization & Size-Gate Audit..."
python3 "$ROOT_DIR/scripts/audit_release_artifacts.py" "$RELEASE_DIR" --expected-version "$VERSION" --size-gate

if [ "$SKIP_RETENTION" != "1" ]; then
    python3 "$ROOT_DIR/scripts/enforce_10_version_retention.py"
fi
