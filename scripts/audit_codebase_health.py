#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
CubeX Automated Full-Stack Health & Reliability Doctor
Performs comprehensive auditing across:
1. Backend Safety (Panic protection, Atomic Writes, Go tests, Vet, Memory Limits)
2. Frontend Fluidity (Template function calls, Bundle size, Polling health)
3. Zero-Hardcode & Clean-Room Compliance (Zero legacy words, Zero hardcoded gateway IPs)
4. Release & Desensitization Gating (Zero sensitive terms, Zero flag images, 0 credentials)
5. Live Runtime Health Probes (Isolated sandbox probe via CUBEX_LIVE_PROBE_URL if set)
"""

import os
import sys
import re
import glob
import shutil
import subprocess
import json
import time

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
os.chdir(ROOT)

results = {
    "timestamp": time.strftime("%Y-%m-%d %H:%M:%S"),
    "checks": {},
    "passed": 0,
    "warnings": 0,
    "failures": 0,
    "recommendations": []
}

def log_header(title):
    print("\n" + "="*80)
    print(f"🩺  {title}")
    print("="*80)

def run_cmd(cmd, cwd=None, timeout=60):
    try:
        p = subprocess.run(
            cmd,
            shell=True,
            cwd=cwd or ROOT,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            encoding='utf-8',
            errors='ignore',
            timeout=timeout
        )
        return p.returncode, p.stdout.strip()
    except subprocess.TimeoutExpired:
        return -1, "Command timed out"
    except Exception as e:
        return -1, str(e)

# -------------------------------------------------------------
# CHECK 1: Go Syntax, Vet & Unit Tests
# -------------------------------------------------------------
log_header("CHECK 1: Go Backend Code Quality & Regression Tests")
code, out = run_cmd("go vet ./...", timeout=120)
if code == 0:
    print("  ✓ go vet ./... passed with 0 warnings.")
    results["checks"]["go_vet"] = {"status": "PASS"}
    results["passed"] += 1
else:
    print(f"  ✗ go vet failed:\n{out}")
    results["checks"]["go_vet"] = {"status": "FAIL", "output": out}
    results["failures"] += 1

code, out = run_cmd("go test ./...", timeout=300)
if code == 0:
    print("  ✓ go test ./... all unit tests passed.")
    results["checks"]["go_test"] = {"status": "PASS"}
    results["passed"] += 1
else:
    print(f"  ✗ go test failed:\n{out}")
    results["checks"]["go_test"] = {"status": "FAIL", "output": out}
    results["failures"] += 1

# -------------------------------------------------------------
# CHECK 2: Concurrency & Panic Protection Analysis
# -------------------------------------------------------------
log_header("CHECK 2: Concurrency, Goroutine & Panic Boundary Analysis")
cubexd_dir = os.path.join(ROOT, "cmd", "cubexd")
engine_dir = os.path.join(ROOT, "internal", "engine")
deployer_dir = os.path.join(ROOT, "internal", "deployer")
cubexd_content = ""
for scan_dir in (cubexd_dir, engine_dir, deployer_dir):
    if not os.path.isdir(scan_dir):
        continue
    for walk_root, _, fnames in os.walk(scan_dir):
        for fname in sorted(fnames):
            if fname.endswith(".go") and not fname.endswith("_test.go"):
                with open(os.path.join(walk_root, fname), "r", encoding="utf-8", errors="ignore") as f:
                    cubexd_content += f.read() + "\n"

# Count raw 'go func(' outside SafeGo wrapper (0 expected when netutil.SafeGo is used)
raw_goroutines = len(re.findall(r'\bgo\s+func\(', cubexd_content))
safego_calls = len(re.findall(r'\bSafeGo\(', cubexd_content))

print(f"  • Raw unguarded go func( in cubexd + engine + deployer: {raw_goroutines}")
print(f"  • SafeGo() guarded goroutines in cubexd + engine + deployer: {safego_calls}")

if raw_goroutines > 0:
    print("  ⚠️  WARNING: Found unguarded raw go func() outside SafeGo(). Unhandled panic in any goroutine may crash daemon.")
    results["checks"]["panic_guard"] = {
        "status": "WARN",
        "raw_goroutines": raw_goroutines,
        "safego_calls": safego_calls
    }
    results["warnings"] += 1
    results["recommendations"].append("Wrap every background go func() with SafeGo(name, fn) so panics are isolated.")
else:
    results["checks"]["panic_guard"] = {"status": "PASS", "safego_calls": safego_calls}
    results["passed"] += 1

# -------------------------------------------------------------
# CHECK 3: Atomic File Persistence Analysis
# -------------------------------------------------------------
log_header("CHECK 3: Storage & Atomic Write Protection Analysis")
raw_writefiles = re.findall(r'os\.WriteFile\([^)]+\)', cubexd_content)
atomic_renames = re.findall(r'os\.Rename\([^)]+\)', cubexd_content)

print(f"  • Direct os.WriteFile calls in cubexd: {len(raw_writefiles)}")
print(f"  • Atomic os.Rename calls in cubexd: {len(atomic_renames)}")

if len(atomic_renames) == 0:
    print("  ⚠️  WARNING: Direct os.WriteFile used without os.Rename atomic swapping. Power cut during write risks 0-byte state file.")
    results["checks"]["atomic_writes"] = {
        "status": "WARN",
        "raw_writes": len(raw_writefiles),
        "atomic_renames": len(atomic_renames)
    }
    results["warnings"] += 1
    results["recommendations"].append("Upgrade state file writes to WriteFileAtomic (tmp write + sync + atomic rename).")
else:
    results["checks"]["atomic_writes"] = {"status": "PASS"}
    results["passed"] += 1

# -------------------------------------------------------------
# CHECK 4: Frontend Performance & Template Bottlenecks
# -------------------------------------------------------------
log_header("CHECK 4: Frontend Rendering & GC Stutter Analysis")
fe_scan_roots = [
    os.path.join(ROOT, "web", "src"),
    os.path.join(ROOT, "web", "deployer"),
]
template_func_calls = []
scanned_vue_count = 0
for fe_root in fe_scan_roots:
    if not os.path.isdir(fe_root):
        continue
    for walk_root, _, fnames in os.walk(fe_root):
        for fname in sorted(fnames):
            if not fname.endswith(".vue"):
                continue
            scanned_vue_count += 1
            vue_path = os.path.join(walk_root, fname)
            rel_vue = os.path.relpath(vue_path, ROOT).replace("\\", "/")
            with open(vue_path, "r", encoding="utf-8", errors="ignore") as f:
                vue_lines = f.readlines()
            in_template = False
            for idx, line in enumerate(vue_lines, 1):
                if "<template" in line:
                    in_template = True
                if "</template>" in line or "<script" in line:
                    in_template = False
                if in_template:
                    m = re.findall(r'v-for="[^"]*in\s+([a-zA-Z0-9_]+)\([^)]*\)"', line)
                    for fn in m:
                        template_func_calls.append((f"{rel_vue}:{idx}", fn, line.strip()))

if scanned_vue_count > 0:
    print(f"  • Template function calls inside v-for ({scanned_vue_count} Vue files): {len(template_func_calls)}")
    for loc, fn, line in template_func_calls[:5]:
        print(f"    {loc}: {fn}() -> {line[:80]}...")

    if len(template_func_calls) > 0:
        print("  ⚠️  WARNING: Functions called in template v-for re-evaluate on every render tick causing GC stutter.")
        results["checks"]["frontend_template"] = {
            "status": "WARN",
            "calls_count": len(template_func_calls)
        }
        results["warnings"] += 1
        results["recommendations"].append("Replace template v-for function calls (e.g. getSubNodes) with computed dictionary lookups.")
    else:
        results["checks"]["frontend_template"] = {"status": "PASS", "vue_files": scanned_vue_count}
        results["passed"] += 1

# Check npm build (清零式构建：强制先清空 cmd/cubexd/dist 杜绝旧 hash 残余入包)
print("  • Verifying zero-residue production bundle compilation with Vite...")
if not os.path.exists(os.path.join(ROOT, "web", "node_modules")):
    print("  • web/node_modules not found, skipping Vite build in lightweight worktree.")
    results["checks"]["frontend_build"] = {"status": "SKIP", "reason": "node_modules not found"}
else:
    dist_dir = os.path.join(ROOT, "cmd", "cubexd", "dist")
    if os.path.isdir(dist_dir):
        shutil.rmtree(dist_dir, ignore_errors=True)
    code, out = run_cmd("npm.cmd run build", cwd=os.path.join(ROOT, "web"))
    if code == 0:
        print("  ✓ Vite production build succeeded.")
        # Run precompression immediately to eliminate raw uncompressed assets
        run_cmd(f'python "{os.path.join(ROOT, "scripts", "precompress_dist.py")}"')
        results["checks"]["frontend_build"] = {"status": "PASS"}
        results["passed"] += 1
    else:
        print(f"  ✗ Vite build failed:\n{out}")
        results["checks"]["frontend_build"] = {"status": "FAIL", "output": out}
        results["failures"] += 1

# Check for Zero-Flag-Emoji Compliance (Rule 5 & Rule 13)
flag_pattern = re.compile(r'[\U0001F1E6-\U0001F1FF]{2}')
flag_violations = []
for fe_root in fe_scan_roots:
    if not os.path.isdir(fe_root):
        continue
    for root, dirs, files in os.walk(fe_root):
        for f in files:
            if f.endswith(('.vue', '.js', '.ts', '.html')):
                p = os.path.join(root, f)
                with open(p, 'r', encoding='utf-8', errors='ignore') as fp:
                    for lno, line in enumerate(fp, 1):
                        if flag_pattern.search(line):
                            flag_violations.append((os.path.relpath(p, ROOT), lno, line.strip()))

if len(flag_violations) > 0:
    print(f"  ⚠️  WARNING: Found {len(flag_violations)} forbidden flag emojis in frontend code!")
    for p, lno, l in flag_violations[:5]:
        print(f"    {p}:{lno} -> {l[:60]}")
    results["checks"]["frontend_flags"] = {"status": "FAIL", "count": len(flag_violations)}
    results["failures"] += 1
else:
    print("  ✓ Zero flag emojis in UI verified (Rule 5 & Rule 13 clean).")
    results["checks"]["frontend_flags"] = {"status": "PASS"}
    results["passed"] += 1

# Check for Legacy Scripts Bloat in scripts/ root (Rule 13)
scripts_root_files = [f for f in os.listdir(os.path.join(ROOT, "scripts")) if os.path.isfile(os.path.join(ROOT, "scripts", f))]
if len(scripts_root_files) > 25:
    print(f"  ⚠️  WARNING: scripts/ contains {len(scripts_root_files)} files (excessive clutter, limit is 25).")
    results["checks"]["scripts_hygiene"] = {"status": "WARN", "file_count": len(scripts_root_files)}
    results["warnings"] += 1
else:
    print("  ✓ scripts/ root hygiene verified ({}/25 core production files).".format(len(scripts_root_files)))
    results["checks"]["scripts_hygiene"] = {"status": "PASS"}
    results["passed"] += 1

# Guardrail: Prevent raw English sentences or raw err.Error() from leaking into 24h health timeline
def _extract_paren_call(lines, start_idx, open_col, max_lines=6):
    depth = 0
    started = False
    chunks = []
    for j in range(start_idx, min(start_idx + max_lines, len(lines))):
        s = lines[j][open_col:] if j == start_idx else lines[j]
        for k, ch in enumerate(s):
            if ch == "(":
                depth += 1
                started = True
            elif ch == ")":
                depth -= 1
                if started and depth <= 0:
                    chunks.append(s[:k + 1])
                    return "".join(chunks)
        chunks.append(s)
    return "".join(chunks)

timeline_en_violations = []
timeline_en_phrase_re = re.compile(r'"[^"]*\b[A-Za-z]{4,}\s+[A-Za-z]{3,}\s+[A-Za-z]{3,}\b[^"]*"')
for scan_dir in (os.path.join(ROOT, "cmd"), os.path.join(ROOT, "internal")):
    for walk_root, _, fnames in os.walk(scan_dir):
        for fname in sorted(fnames):
            if not fname.endswith(".go") or fname.endswith("_test.go"):
                continue
            fpath = os.path.join(walk_root, fname)
            with open(fpath, "r", encoding="utf-8", errors="ignore") as tfp:
                lines = tfp.readlines()
            for idx, line in enumerate(lines):
                rec_pos = line.find(".Record(")
                if rec_pos != -1 and ("telemetry." in line or "recorder.Record(" in line):
                    snippet = _extract_paren_call(lines, idx, rec_pos + len(".Record"))
                    if "err.Error()" in snippet or timeline_en_phrase_re.search(snippet):
                        timeline_en_violations.append(f"{os.path.relpath(fpath, ROOT)}:{idx + 1}")
if timeline_en_violations:
    print(f"  ✗ Found non-Chinese / raw error injection in timeline.Record(): {timeline_en_violations}")
    results["checks"]["timeline_zh_guard"] = {"status": "FAIL", "violations": timeline_en_violations}
    results["failures"] += 1

# -------------------------------------------------------------
# CHECK 5: Clean-Room & Zero-Hardcode Network Compliance
# -------------------------------------------------------------
log_header("CHECK 5: Clean-Room & Zero-Hardcode Gateway Policy Compliance")
legacy_matches = []
hardcoded_ip_matches = []
sensitive_word_matches = []
legacy_regex = re.compile(r'open[-_]?box|ros[-_]?box', re.I)
hardcoded_ip_regex = re.compile(r'(?<![0-9])(?:10\.0\.0\.(?:1|2|7|11|228)|192\.168\.(?:1|0|88)\.(?:1|2|7|11))(?!/[0-9])')
sensitive_word_regex = re.compile(r'科学上网|翻墙|梯子|偷跑|绝对安全|加密通道')

EXCLUDE_DIRS = {".git", "dist", "node_modules", "bin", "scratch", ".gemini", "docs", "video_materials", "scripts", "aerial-tv", "cleanyourtv", "packaging", "dist-fpk", "build", "data", "etc", "oppo-dv-mkv-v2.1.2-beta-full"}
EXCLUDE_EXTS = {".dat", ".bin", ".png", ".jpg", ".svg", ".ico", ".mp4", ".tar", ".gz", ".zip", ".md", ".ttf", ".woff", ".woff2", ".otf", ".apk", ".txt"}
for root, dirs, files in os.walk(ROOT):
    dirs[:] = [d for d in dirs if d not in EXCLUDE_DIRS]
    for file in files:
        ext = os.path.splitext(file)[1].lower()
        if ext in EXCLUDE_EXTS or file.endswith("_test.go") or file in ("mock.js", "package-lock.json", "fetch_screenshot.py", "launch_aerial.py", "list_apps.py"):
            continue
        filepath = os.path.join(root, file)
        relpath = os.path.relpath(filepath, ROOT).replace("\\", "/")
        if "dist/" in relpath:
            continue
        # Only enforce strict zero-hardcode IP check on business Go/Vue/JS source
        in_business_src = relpath.startswith(("cmd/", "internal/", "web/src/", "web/deployer/"))
        try:
            with open(filepath, "r", encoding="utf-8", errors="ignore") as f:
                for idx, line in enumerate(f, 1):
                    stripped = line.strip()
                    if legacy_regex.search(line):
                        legacy_matches.append((relpath, idx, stripped))
                    if in_business_src and hardcoded_ip_regex.search(line):
                        code_part = line.split("//", 1)[0].strip()
                        if not code_part or stripped.startswith(("//", "#", "/*", "*", "<!--")):
                            continue
                        if not hardcoded_ip_regex.search(code_part):
                            continue
                        # Allow explicit user-facing example strings in error messages / schema placeholders
                        if "例如" in code_part or "例:" in code_part or "placeholder=" in code_part.lower():
                            continue
                        hardcoded_ip_matches.append((relpath, idx, stripped))
                    if in_business_src and sensitive_word_regex.search(line):
                        code_part = line.split("//", 1)[0].strip()
                        if code_part and not stripped.startswith(("//", "#", "/*", "*", "<!--")) and sensitive_word_regex.search(code_part):
                            sensitive_word_matches.append((relpath, idx, stripped))
        except Exception:
            pass

print(f"  • Legacy brand matches (Open-Box / ros-box): {len(legacy_matches)}")
if len(legacy_matches) == 0:
    print("  ✓ 100% Clean-Room compliance verified.")
    results["checks"]["clean_room"] = {"status": "PASS"}
    results["passed"] += 1
else:
    print(f"  ✗ Detected {len(legacy_matches)} legacy brand references!")
    results["checks"]["clean_room"] = {"status": "FAIL", "matches": legacy_matches[:5]}
    results["failures"] += 1

print(f"  • Active hardcoded private host IP occurrences in business src: {len(hardcoded_ip_matches)}")
if len(hardcoded_ip_matches) == 0 and len(sensitive_word_matches) == 0:
    print("  ✓ Zero hardcoded private host IPs & zero sensitive words in business Go/Vue source.")
    results["checks"]["hardcoded_ips"] = {"status": "PASS", "count": 0}
    results["passed"] += 1
else:
    for p, lno, l in hardcoded_ip_matches[:10]:
        print(f"    ✗ {p}:{lno} -> {l[:100]}")
    for p, lno, l in sensitive_word_matches[:10]:
        print(f"    ✗ [SENSITIVE] {p}:{lno} -> {l[:100]}")
    results["checks"]["hardcoded_ips"] = {
        "status": "FAIL",
        "count": len(hardcoded_ip_matches) + len(sensitive_word_matches),
        "matches": (hardcoded_ip_matches + sensitive_word_matches)[:10],
    }
    results["failures"] += 1

# -------------------------------------------------------------
# CHECK 6: Release Desensitization Gating Audit
# -------------------------------------------------------------
log_header("CHECK 6: Pre-Release Desensitization & Zero-Sensitive-Word Audit")
audit_script = os.path.join(ROOT, "scripts", "audit_release_artifacts.py")
if os.path.exists(audit_script):
    code, out = run_cmd(f"python \"{audit_script}\"")
    if code == 0:
        print("  ✓ scripts/audit_release_artifacts.py PASSED (0 subscriptions, 0 nodes, 0 credentials, 0 sensitive terms).")
        results["checks"]["release_audit"] = {"status": "PASS"}
        results["passed"] += 1
    else:
        print(f"  ✗ Release audit failed:\n{out}")
        results["checks"]["release_audit"] = {"status": "FAIL", "output": out}
        results["failures"] += 1

# -------------------------------------------------------------
# CHECK 7: Live Runtime Inspection (Optional via CUBEX_LIVE_PROBE_URL)
# -------------------------------------------------------------
log_header("CHECK 7: Live Deployment & Dual-Engine Runtime Health Probe")
probe_url = os.environ.get("CUBEX_LIVE_PROBE_URL", "").strip()
if probe_url:
    try:
        import urllib.request
        req = urllib.request.Request(probe_url)
        with urllib.request.urlopen(req, timeout=3) as resp:
            live_status = json.loads(resp.read().decode("utf-8"))
            print(f"  ✓ Live CubeX daemon reachable ({probe_url})!")
            print(f"    - Active Engine: {live_status.get('active_engine')}")
            print(f"    - Core Memory RSS: {live_status.get('core_memory_mb'):.2f} MB")
            print(f"    - Running Goroutines: {live_status.get('goroutines')}")
            print(f"    - Total Proxies: {live_status.get('total_proxies')}")
            results["checks"]["live_runtime"] = {"status": "PASS", "data": live_status}
            results["passed"] += 1
    except Exception as e:
        print(f"  • Live daemon ({probe_url}) currently offline or unreachable ({e}).")
        results["checks"]["live_runtime"] = {"status": "OFFLINE"}
else:
    print("  • Skipping live probe (set CUBEX_LIVE_PROBE_URL to probe an isolated sandbox instance).")
    results["checks"]["live_runtime"] = {"status": "SKIP"}

# -------------------------------------------------------------
# CHECK 8: Atomic Multi-File Version Consistency Gating
# -------------------------------------------------------------
log_header("CHECK 8: Atomic Multi-File Version Consistency Gating")
files_to_verify = {
    'cmd/cubexd/main.go': r'version\s*=\s*"(?:Test\s+)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'internal/ros/updater.go': r'return\s*"(?:Test\s+)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'meta.json': r'"version":\s*"(?:Test\s+)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'web/package.json': r'"version":\s*"([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'scripts/install.sh': r'REL_TAG="(?:Test-)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'install.sh': r'REL_TAG="(?:Test-)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)"',
    'README.md': r'https://img\.shields\.io/badge/Version-(?:Test[-_\s]*)?v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)-',
}

detected_versions = {}
for p, pat in files_to_verify.items():
    with open(os.path.join(ROOT, p), 'r', encoding='utf-8', errors='ignore') as f:
        content = f.read()
    m = re.search(pat, content)
    detected_versions[p] = m.group(1) if m else 'NOT_FOUND'

# 焊死 SHA256 脚本单一真理源门禁 (scripts/ -> 根目录物理副本一致性校验，绝无 Git symlink)
import hashlib
script_sync_errors = []
for sname, src_rel in [('install.sh', 'scripts/install.sh'), ('setup-routeros-v7.rsc', 'scripts/ros/setup-routeros-v7.rsc')]:
    src_f = os.path.join(ROOT, src_rel)
    dst_f = os.path.join(ROOT, sname)
    if not os.path.exists(src_f):
        script_sync_errors.append(f"{src_rel} missing")
        continue
    if not os.path.exists(dst_f):
        script_sync_errors.append(f"Root {sname} missing")
        continue
    h_src = hashlib.sha256(open(src_f, 'rb').read()).hexdigest()
    h_dst = hashlib.sha256(open(dst_f, 'rb').read()).hexdigest()
    if h_src != h_dst:
        script_sync_errors.append(f"{sname} SHA256 mismatch ({src_rel} vs root {sname})")

unique_versions = set(detected_versions.values())
if len(unique_versions) == 1 and 'NOT_FOUND' not in unique_versions and not script_sync_errors:
    v_num = list(unique_versions)[0]
    display_tag = f"v{v_num}" if not v_num.startswith("v") else v_num
    print(f"  ✓ 100% Atomic Consistency PASS: All {len(files_to_verify)} core files strictly aligned at {display_tag} (Tag: {display_tag})")
    print(f"  ✓ Single-Source-of-Truth SHA256 PASSED (install.sh & setup-routeros-v7.rsc)")
    results["checks"]["version_consistency"] = {"status": "PASS", "version": display_tag}
    results["passed"] += 1
else:
    err_msg = f"Version divergence: {detected_versions}"
    if script_sync_errors:
        err_msg += f" | Script SHA256 Sync Errors: {script_sync_errors}"
    print(f"  ✗ {err_msg}")
    results["checks"]["version_consistency"] = {"status": "FAIL", "output": err_msg}
    results["failures"] += 1

# -------------------------------------------------------------
# CHECK 9: Soft Router Triad Real-Machine / VM Gating (ROS x iKuai x iStoreOS)
# -------------------------------------------------------------
log_header("CHECK 9: Soft Router Triad Gating (ROS x iKuai x iStoreOS)")
triad_script = os.path.join(ROOT, "scripts", "verify_big_three_routers.py")
if os.path.exists(triad_script):
    code, out = run_cmd(f"python \"{triad_script}\"")
    if code == 0:
        print("  ✓ Soft Router Triad (ROS x iKuai 4.0 x iStoreOS) 100% PASS.")
        results["checks"]["triad_gate"] = {"status": "PASS"}
        results["passed"] += 1
    else:
        print(f"  ✗ Soft Router Triad Verification Failed:\n{out}")
        results["checks"]["triad_gate"] = {"status": "FAIL", "output": out}
        results["failures"] += 1
else:
    print("  • scripts/verify_big_three_routers.py not found.")

# -------------------------------------------------------------
# CHECK 10: Modular Installer Parity & POSIX/Bash Syntax Gate
# -------------------------------------------------------------
log_header("CHECK 10: Modular Installer Parity & Shell Syntax Gate")
build_inst_script = os.path.join(ROOT, "scripts", "build_installers.py")
installer_gate_errors = []
if not os.path.exists(build_inst_script):
    installer_gate_errors.append("Missing scripts/build_installers.py")
else:
    b_code, b_out = run_cmd(f"python \"{build_inst_script}\" --check")
    if b_code != 0:
        installer_gate_errors.append(f"Installer parity check failed: {b_out}")

def find_shell_bin(name):
    import shutil
    found = shutil.which(name)
    if found:
        return found
    for cand in [
        os.path.join(r"C:\Program Files\Git\bin", f"{name}.exe"),
        os.path.join(r"C:\Program Files\Git\usr\bin", f"{name}.exe"),
        f"/bin/{name}",
        f"/usr/bin/{name}",
    ]:
        if os.path.exists(cand):
            return cand
    return None

def strip_quoted_heredocs(lines):
    kept = []
    delim = None
    for idx, line in enumerate(lines, 1):
        s = line.strip()
        if delim is not None:
            if s == delim:
                delim = None
            continue
        m_hd = re.search(r"<<-?\s*['\"]?([A-Za-z0-9_]+)['\"]?", line)
        if m_hd and not line.lstrip().startswith("#"):
            # Only skip blocks whose heredoc delimiter is single-quoted (written inside remote bash/config) or service payloads
            if "'" in line[m_hd.start():m_hd.end()]:
                delim = m_hd.group(1)
        kept.append((idx, line))
    return kept

sh_bin = find_shell_bin("sh")
bash_bin = find_shell_bin("bash")
posix_scripts = [
    "scripts/install.sh",
    "install.sh",
    "scripts/docker/entrypoint.sh",
    "scripts/modules/istoreos_uninstall.sh",
]
bash_scripts = [
    "scripts/package_release.sh",
    "scripts/build.sh",
]
strict_bashism_patterns = [
    (r'(^|[;&|(\s])\[\[(\s|$)', "[["),
    (r'(^|[;&|\s])declare\s+', "declare"),
    (r'(^|[;&|\s])source\s+', "source (use '.')"),
    (r'&>\s*\S', "&> redirect"),
    (r'<<<', "<<< herestring"),
    (r'(^|[;&|\s])echo\s+-[a-zA-Z]*e\b', "echo -e (use printf)"),
    (r'(^|[;&|\s])read\s+(?:-[a-zA-Z]*\s+)*-[a-zA-Z]*[pt]', "read -p/-t"),
    (r'(^|[;&|\s])grep\s+(?:-[a-zA-Z]*\s+)*-[a-zA-Z]*P', "grep -P (PCRE unsupported in BusyBox)"),
    (r'(^|[;&|\s])sort\s+(?:-[a-zA-Z]*\s+)*-[a-zA-Z]*V', "sort -V (unsupported in BusyBox)"),
    (r'(^|[;&|\s])wget\s+(?:-[a-zA-Z]*\s+)*(?:-4|--spider)\b', "wget -4/--spider (unsupported in BusyBox)"),
    (r'(^|[;&|\s])which\s+', "which (use command -v)"),
]

for rel in posix_scripts:
    abspath = os.path.join(ROOT, rel)
    if not os.path.exists(abspath):
        installer_gate_errors.append(f"Missing POSIX script: {rel}")
        continue
    if sh_bin:
        sc, so = run_cmd(f"\"{sh_bin}\" -n \"{abspath}\"")
        if sc != 0:
            installer_gate_errors.append(f"sh -n failed on {rel}: {so}")
    raw_lines = open(abspath, "r", encoding="utf-8", errors="ignore").readlines()
    for lno, line in strip_quoted_heredocs(raw_lines):
        if line.lstrip().startswith("#"):
            continue
        for pat, label in strict_bashism_patterns:
            if re.search(pat, line):
                installer_gate_errors.append(f"POSIX bashism '{label}' in {rel}:{lno}: {line.strip()[:80]}")

for rel in bash_scripts:
    abspath = os.path.join(ROOT, rel)
    if not os.path.exists(abspath):
        installer_gate_errors.append(f"Missing bash script: {rel}")
        continue
    if bash_bin:
        bc, bo = run_cmd(f"\"{bash_bin}\" -n \"{abspath}\"")
        if bc != 0:
            installer_gate_errors.append(f"bash -n failed on {rel}: {bo}")

if installer_gate_errors:
    for err in installer_gate_errors:
        print(f"  ✗ {err}")
    results["checks"]["installer_parity_gate"] = {"status": "FAIL", "errors": installer_gate_errors}
    results["failures"] += 1
else:
    print(f"  ✓ Installer Parity (--check) + POSIX sh -n ({len(posix_scripts)}) + bash -n ({len(bash_scripts)}) PASSED.")
    results["checks"]["installer_parity_gate"] = {"status": "PASS"}
    results["passed"] += 1

# -------------------------------------------------------------
# CHECK 11: Frontend / CLI / Ops-Script <-> Backend /api Route Contract Gate
# -------------------------------------------------------------
log_header("CHECK 11: Full-Stack /api Route Contract & Zero-Orphan Gate")
be_routes = set()
be_route_scan_dirs = [
    os.path.join(ROOT, "cmd", "cubexd"),
    os.path.join(ROOT, "internal", "deployer"),
]
for bdir in be_route_scan_dirs:
    if not os.path.isdir(bdir):
        continue
    for walk_root, _, fnames in os.walk(bdir):
        for fn in fnames:
            if not fn.endswith(".go") or fn.endswith("_test.go"):
                continue
            txt = open(os.path.join(walk_root, fn), "r", encoding="utf-8", errors="ignore").read()
            for m in re.finditer(r'mux\.(?:HandleFunc|Handle)\(\s*"(/api/[^"]+)"', txt):
                be_routes.add(m.group(1))

fe_routes = set()
fe_refs = {}
for fe_root in fe_scan_roots:
    if not os.path.isdir(fe_root):
        continue
    for root_dir, _, files in os.walk(fe_root):
        for fn in files:
            if not fn.endswith((".js", ".vue")) or fn == "mock.js":
                continue
            txt = open(os.path.join(root_dir, fn), "r", encoding="utf-8", errors="ignore").read()
            for m in re.finditer(r'[\'"`](/api/[a-zA-Z0-9_\-\${}\./]+)', txt):
                start = m.start()
                prefix_ctx = txt[max(0, start - 12):start]
                if "http" in prefix_ctx:
                    continue
                r = m.group(1).split("?")[0]
                if "${" in r:
                    r = r.split("${")[0]
                fe_routes.add(r)
                fe_refs.setdefault(r, []).append(fn)

cli_routes = set()
cli_dir = os.path.join(ROOT, "cmd", "cubex")
if os.path.isdir(cli_dir):
    for fn in sorted(os.listdir(cli_dir)):
        if fn.endswith(".go") and not fn.endswith("_test.go"):
            txt = open(os.path.join(cli_dir, fn), "r", encoding="utf-8", errors="ignore").read()
            for m in re.finditer(r'doJSON(?:Get|Post)\(\s*"(/[^"?]+)', txt):
                sub_p = m.group(1).strip()
                cli_routes.add(sub_p if sub_p.startswith("/api/") else f"/api/v1{sub_p}")

script_routes = set()
for s_rel in ("scripts/install.sh", "scripts/modules/common.sh", "scripts/modules/platform_linux.sh", "scripts/modules/platform_istoreos_run.sh", "scripts/modules/platform_openwrt_docker.sh"):
    s_abs = os.path.join(ROOT, s_rel)
    if os.path.isfile(s_abs):
        txt = open(s_abs, "r", encoding="utf-8", errors="ignore").read()
        for m in re.finditer(r'(/api/[a-zA-Z0-9_\-/]+)', txt):
            script_routes.add(m.group(1))

def _route_matches_be(caller_route, backend_set):
    return (
        (caller_route in backend_set)
        or any(caller_route.startswith(b) for b in backend_set if b.endswith("/"))
        or any(b.startswith(caller_route) for b in backend_set if caller_route.endswith("/"))
    )

dead_fe_routes = [
    f"{r} ({', '.join(sorted(set(fe_refs.get(r, []))))})"
    for r in sorted(fe_routes)
    if not _route_matches_be(r, be_routes)
]
dead_cli_routes = [r for r in sorted(cli_routes) if not _route_matches_be(r, be_routes)]
dead_script_routes = [r for r in sorted(script_routes) if not _route_matches_be(r, be_routes)]

active_caller_routes = fe_routes | cli_routes | script_routes

CORE_OPS_EXACT = {
    "/api/health",
    "/api/status",
    "/api/v1/status",
    "/api/v1/mcp",
    "/api/v1/telemetry/stream",
    "/api/v1/dns/fake-ip-filter",
}
CORE_OPS_PREFIXES = (
    "/api/v1/ros/",
    "/api/v1/host/triad/",
    "/api/v1/host/ikuai/",
    "/api/v1/host/openwrt/",
    "/api/v1/backup/",
    "/api/v1/upstream/",
    "/api/v1/deployer/",
)

direct_wired_be = []
ops_retained_be = []
orphan_be_routes = []

for b in sorted(be_routes):
    used_by_caller = (
        (b in active_caller_routes)
        or any(c.startswith(b) for c in active_caller_routes if b.endswith("/"))
        or any(b.startswith(c) and c.endswith("/") for c in active_caller_routes)
    )
    if used_by_caller:
        direct_wired_be.append(b)
    elif b in CORE_OPS_EXACT or b.startswith(CORE_OPS_PREFIXES):
        ops_retained_be.append(b)
    else:
        orphan_be_routes.append(b)

fe_match_pct = 100.0 if not fe_routes else round((len(fe_routes) - len(dead_fe_routes)) * 100.0 / len(fe_routes), 2)
direct_cov_pct = 100.0 if not be_routes else round(len(direct_wired_be) * 100.0 / len(be_routes), 2)
contract_align_pct = 100.0 if not be_routes else round((len(direct_wired_be) + len(ops_retained_be)) * 100.0 / len(be_routes), 2)

if dead_fe_routes or dead_cli_routes or dead_script_routes or orphan_be_routes:
    for d in dead_fe_routes:
        print(f"  ✗ Dead Frontend API reference (no backend handler): {d}")
    for d in dead_cli_routes:
        print(f"  ✗ Dead CLI API reference (no backend handler): {d}")
    for d in dead_script_routes:
        print(f"  ✗ Dead Script API reference (no backend handler): {d}")
    for u in orphan_be_routes:
        print(f"  ✗ Orphan Backend API route (0 references in FE/CLI/Scripts & not core ops): {u}")
    results["checks"]["api_route_contract"] = {
        "status": "FAIL",
        "be_count": len(be_routes),
        "fe_count": len(fe_routes),
        "cli_count": len(cli_routes),
        "script_count": len(script_routes),
        "dead_fe": dead_fe_routes,
        "dead_cli": dead_cli_routes,
        "dead_scripts": dead_script_routes,
        "orphan_be": orphan_be_routes,
        "fe_match_rate_pct": fe_match_pct,
        "direct_coverage_pct": direct_cov_pct,
        "contract_alignment_pct": contract_align_pct,
    }
    results["failures"] += 1
else:
    print(
        f"  ✓ /api Route Contract PASS: {len(be_routes)} BE routes "
        f"({len(direct_wired_be)} direct FE/CLI/Script wired [{direct_cov_pct}%] + {len(ops_retained_be)} core ops/compat retained), "
        f"{len(fe_routes)} FE endpoints ({fe_match_pct}% matched), {len(cli_routes)} CLI endpoints, 0 orphan routes ({contract_align_pct}% aligned)."
    )
    results["checks"]["api_route_contract"] = {
        "status": "PASS",
        "be_count": len(be_routes),
        "fe_count": len(fe_routes),
        "cli_count": len(cli_routes),
        "script_count": len(script_routes),
        "direct_wired_count": len(direct_wired_be),
        "ops_retained_count": len(ops_retained_be),
        "fe_match_rate_pct": fe_match_pct,
        "direct_coverage_pct": direct_cov_pct,
        "contract_alignment_pct": contract_align_pct,
    }
    results["passed"] += 1

# -------------------------------------------------------------
# CHECK 12: Zero-Orphan Vue Component & Clean Dist Assets Gate
# -------------------------------------------------------------
log_header("CHECK 12: Zero-Orphan Vue Components & Clean Dist Asset Gate")
all_fe_sources = {}
for fe_root in fe_scan_roots:
    if not os.path.isdir(fe_root):
        continue
    for walk_root, _, fnames in os.walk(fe_root):
        for fn in fnames:
            if fn.endswith((".vue", ".js", ".ts")):
                fullp = os.path.join(walk_root, fn)
                all_fe_sources[fullp] = open(fullp, "r", encoding="utf-8", errors="ignore").read()

orphan_components = []
comp_roots = [
    os.path.join(ROOT, "web", "src", "components"),
    os.path.join(ROOT, "web", "deployer", "components"),
]
comp_total = 0
for croot in comp_roots:
    if not os.path.isdir(croot):
        continue
    for walk_root, _, fnames in os.walk(croot):
        for fn in sorted(fnames):
            if not fn.endswith(".vue"):
                continue
            comp_total += 1
            comp_path = os.path.join(walk_root, fn)
            comp_name = os.path.splitext(fn)[0]
            referenced = False
            for src_path, src_txt in all_fe_sources.items():
                if os.path.normpath(src_path) == os.path.normpath(comp_path):
                    continue
                if comp_name in src_txt:
                    referenced = True
                    break
            if not referenced:
                orphan_components.append(os.path.relpath(comp_path, ROOT).replace("\\", "/"))

# Check that dist/assets has no stale unreferenced uncompressed leftovers
dist_leftovers = []
dist_assets_dir = os.path.join(ROOT, "cmd", "cubexd", "dist", "assets")
if os.path.isdir(dist_assets_dir):
    for fn in sorted(os.listdir(dist_assets_dir)):
        if fn.endswith((".js", ".css")):
            dist_leftovers.append(fn)

if orphan_components or dist_leftovers:
    for oc in orphan_components:
        print(f"  ✗ Orphan unused Vue component: {oc}")
    for dl in dist_leftovers[:10]:
        print(f"  ✗ Uncompressed leftover in dist/assets (run precompress_dist.py): {dl}")
    results["checks"]["frontend_hygiene_gate"] = {
        "status": "FAIL",
        "orphan_components": orphan_components,
        "dist_leftovers": dist_leftovers,
    }
    results["failures"] += 1
else:
    print(f"  ✓ Zero-Orphan Vue Component Gate PASSED ({comp_total} components 100% referenced, dist/assets clean).")
    results["checks"]["frontend_hygiene_gate"] = {"status": "PASS", "components": comp_total}
    results["passed"] += 1

# -------------------------------------------------------------
# CHECK 13: Site-Wide Modal Three-Close Contract & Zero-Fake-Chrome Gate
# -------------------------------------------------------------
log_header("CHECK 13: Site-Wide Modal Close Contract (✕ + Esc) & Zero-Fake-Chrome Gate")
modal_violations = []
modal_files = []
for mdir in (
    os.path.join(ROOT, "web", "src", "components", "modals"),
    os.path.join(ROOT, "web", "deployer", "components"),
):
    if not os.path.isdir(mdir):
        continue
    for fn in sorted(os.listdir(mdir)):
        if not fn.endswith(".vue"):
            continue
        if "Modal" in fn or "Dialog" in fn:
            modal_files.append(os.path.join(mdir, fn))

for mf in modal_files:
    rel = os.path.relpath(mf, ROOT).replace("\\", "/")
    txt = open(mf, "r", encoding="utf-8", errors="ignore").read()
    # 1. Explicit close button check
    has_close_btn = bool(
        re.search(r'(?:aria-label="[^"]*关闭|✕|&times;|>关闭<|closeDialog|closeModal|resolveConfirmDialog|cancel)', txt)
    )
    if not has_close_btn:
        modal_violations.append(f"{rel}: missing explicit close button")
    # 2. Escape key dismiss contract (native <dialog> @cancel or Escape keydown listener)
    has_esc = bool(
        re.search(r'<dialog\b|Escape|@keydown\.esc|@cancel', txt)
    )
    if not has_esc:
        modal_violations.append(f"{rel}: missing Escape key close contract")
    # 3. Forbid fake macOS decorative traffic-light dots in modal headers
    if "bg-rose-500/80" in txt and "bg-amber-500/80" in txt and "bg-emerald-500/80" in txt:
        modal_violations.append(f"{rel}: contains forbidden fake macOS decorative traffic-light dots")

if modal_violations:
    for mv in modal_violations:
        print(f"  ✗ Modal contract violation: {mv}")
    results["checks"]["modal_close_contract"] = {"status": "FAIL", "violations": modal_violations}
    results["failures"] += 1
else:
    print(f"  ✓ Modal Three-Close Contract & Zero-Fake-Chrome Gate PASSED ({len(modal_files)} modal components verified).")
    results["checks"]["modal_close_contract"] = {"status": "PASS", "modals": len(modal_files)}
    results["passed"] += 1


# -------------------------------------------------------------
# SUMMARY & DIAGNOSTIC REPORT
# -------------------------------------------------------------
log_header("CUBEX HEALTH DOCTOR DIAGNOSTIC SUMMARY")
print(f"Total Checks Executed : {results['passed'] + results['warnings'] + results['failures']}")
print(f"Checks Passed         : {results['passed']} ✅")
print(f"Warnings Detected     : {results['warnings']} ⚠️")
print(f"Critical Failures     : {results['failures']} ❌")

if results["recommendations"]:
    print("\nActionable Improvements Identified:")
    for i, rec in enumerate(results["recommendations"], 1):
        print(f"  {i}. {rec}")

report_file = os.path.join(ROOT, "scratch", "health_audit_report.json")
os.makedirs(os.path.dirname(report_file), exist_ok=True)
with open(report_file, "w", encoding="utf-8") as f:
    json.dump(results, f, indent=2, ensure_ascii=False)
print(f"\nSaved structured audit report to: {report_file}")

if results["failures"] > 0:
    print("\n❌ Full-Stack Health Audit FAILED! Release Gating BLOCKED.")
    sys.exit(1)
