#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
CubeX Atomic Version Management & Multi-File Consistency Synchronization
Ensures 100% atomic version alignment across all 9 core backend, frontend,
installer, and release script files.
"""
import sys
import os
import re
import subprocess

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
os.chdir(ROOT)

if len(sys.argv) < 2 or not sys.argv[1].strip():
    print("Usage: python scripts/bump_version.py <version>  (e.g. v10.0.5)", file=sys.stderr)
    sys.exit(2)
RAW_ARG = sys.argv[1]
CLEAN_NUM = re.sub(r"^(?:Test[-_\s]*)?v?", "", RAW_ARG.strip(), flags=re.IGNORECASE)

# 永久规约：minor / patch 必须为 0-9 单数字十进制进位（例如 v10.0.9 -> v10.1.0，严禁 v10.0.10）
_ver_parts = CLEAN_NUM.split(".")
if not re.fullmatch(r"[0-9]+\.[0-9]+(?:\.[0-9]+)?", CLEAN_NUM):
    print(f"❌ 非法版本号格式: {RAW_ARG}（仅支持如 v10.0.9 或 v10.1.0）", file=sys.stderr)
    sys.exit(2)
if len(_ver_parts) >= 2 and (len(_ver_parts[1]) != 1 or not _ver_parts[1].isdigit()):
    print(
        f"❌ 违反单数字进位铁律: minor='{_ver_parts[1]}' 必须为 0-9 单数字（如 v10.9.9 之后应进位为 v11.0.0）",
        file=sys.stderr,
    )
    sys.exit(2)
if len(_ver_parts) == 3 and (len(_ver_parts[2]) != 1 or not _ver_parts[2].isdigit()):
    print(
        f"❌ 违反单数字进位铁律: patch='{_ver_parts[2]}' 必须为 0-9 单数字（例如 v10.0.9 之后必须进位为 v10.1.0，严禁 v10.0.10）",
        file=sys.stderr,
    )
    sys.exit(2)

TARGET_VER = f"v{CLEAN_NUM}"
TARGET_TAG = f"v{CLEAN_NUM}"
TARGET_WEB = CLEAN_NUM

def replace_in_file(path, pattern, repl, count=0):
    with open(path, 'r', encoding='utf-8') as f:
        content = f.read()
    new_content = re.sub(pattern, repl, content, count=count)
    if new_content != content:
        with open(path, 'w', encoding='utf-8', newline='') as f:
            f.write(new_content)
        print(f"✓ Updated {path}")
    else:
        print(f"- No change in {path}")

print(f"🚀 Atomically bumping CubeX version to {TARGET_VER} ({TARGET_TAG})...")

# 1. cmd/cubexd/main.go
replace_in_file("cmd/cubexd/main.go", r'version\s*=\s*"(?:Test\s+)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?"', f'version = "{TARGET_VER}"')
replace_in_file("cmd/cubexd/main.go", r'srv\.mcpServer\s*=\s*mcp\.NewServer\(srv,\s*"(?:Test\s+)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?"\)', f'srv.mcpServer = mcp.NewServer(srv, "{TARGET_VER}")')

# 2. internal/ros/updater.go
replace_in_file("internal/ros/updater.go", r'func \(m \*Manager\) getLocalPanelVersion\(\) string \{\s*return "(?:Test\s+)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?"', f'func (m *Manager) getLocalPanelVersion() string {{\n\treturn "{TARGET_VER}"')
replace_in_file("internal/ros/updater.go", r'latestPanel\s*=\s*"(?:Test\s+)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?"', f'latestPanel = "{TARGET_VER}"')

# 3. meta.json
replace_in_file("meta.json", r'"version":\s*"(?:Test\s+)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?"', f'"version": "{TARGET_VER}"')

# 4. web/package.json
replace_in_file("web/package.json", r'"version":\s*"[0-9]+\.[0-9]+(?:\.[0-9]+)?"', f'"version": "{TARGET_WEB}"')

# 5. web/src/App.vue fallbacks
with open("web/src/App.vue", "r", encoding="utf-8") as f:
    vue_text = f.read()
vue_text = re.sub(r"\|\|\s*'(?:Test\s+)?v[0-9]+\.[0-9]+(?:\.[0-9]+)?'", f"|| '{TARGET_VER}'", vue_text)
vue_text = re.sub(r"(cubex_version|panel_curr_version|panel_latest_version|mihomo_curr_version|singbox_curr_version|mihomo_latest_version|singbox_latest_version):\s*'(?:Test\s+)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?'", f"\\1: '{TARGET_VER}'", vue_text)
with open("web/src/App.vue", "w", encoding="utf-8", newline='') as f:
    f.write(vue_text)
print("✓ Updated web/src/App.vue fallback versions")

# 6. modular installer source tags & rebuild standalone installers
replace_in_file("scripts/modules/common.sh", r'CUBEX_DEFAULT_TAG="(?:Test-)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?"', f'CUBEX_DEFAULT_TAG="{TARGET_TAG}"')
replace_in_file("scripts/modules/ros/common.rsc", r'CubeX-(?:Test-)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?-ros-', f'CubeX-{TARGET_TAG}-ros-')
if os.path.exists("scripts/fnos/app.json"):
    replace_in_file("scripts/fnos/app.json", r'"version":\s*"(?:Test\s+)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?"', f'"version": "{TARGET_VER}"', count=1)
if os.path.exists("scripts/fnos/docker-compose.yml"):
    replace_in_file("scripts/fnos/docker-compose.yml", r'\(v[0-9]+\.[0-9]+(?:\.[0-9]+)?\)', f'({TARGET_VER})')
    replace_in_file("scripts/fnos/docker-compose.yml", r'image:\s*fyasshole/cubex:(?:latest|v[0-9]+\.[0-9]+(?:\.[0-9]+)?)', f'image: fyasshole/cubex:{TARGET_TAG}')

# 6.5 README.md static Version badge (H1 title remains evergreen)
replace_in_file(
    "README.md",
    r'https://img\.shields\.io/badge/Version-(?:Test[-_\s]*)?v?[0-9]+\.[0-9]+(?:\.[0-9]+)?-',
    f'https://img.shields.io/badge/Version-{TARGET_VER}-',
)

# 7. Rebuild all installers from scripts/modules/ and synchronize root copies
subprocess.run([sys.executable, "scripts/build_installers.py"], check=True)
subprocess.run([sys.executable, "scripts/build_installers.py", "--check"], check=True)

# 8. Verify consistency across core versioned files
print("\n🔍 Verifying atomic version consistency across core files...")
files_to_verify = {
    'cmd/cubexd/main.go': r'version\s*=\s*"(?:Test\s+)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'internal/ros/updater.go': r'return\s*"(?:Test\s+)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'meta.json': r'"version":\s*"(?:Test\s+)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'web/package.json': r'"version":\s*"([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'scripts/install.sh': r'REL_TAG="(?:Test-)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'install.sh': r'REL_TAG="(?:Test-)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'README.md': r'https://img\.shields\.io/badge/Version-(?:Test[-_\s]*)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)-',
}

detected = {}
for p, pat in files_to_verify.items():
    with open(os.path.join(ROOT, p), 'r', encoding='utf-8', errors='ignore') as f:
        content = f.read()
    m = re.search(pat, content)
    detected[p] = m.group(1) if m else 'NOT_FOUND'

unique = set(detected.values())
if len(unique) == 1 and list(unique)[0] == CLEAN_NUM:
    print(f"🎉 100% ATOMIC ALIGNMENT VERIFIED! All {len(files_to_verify)} files strictly set to {TARGET_VER} ({TARGET_TAG})!\n")
else:
    print(f"❌ VERSION DIVERGENCE DETECTED: {detected}")
    sys.exit(1)
