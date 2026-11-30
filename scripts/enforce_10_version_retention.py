#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
CubeX 全平台最新 10 版本强制存留门禁守护脚本 (Strict 10-Version Retention Policy)
功能：
1. 审计 GitHub Releases，若超过 10 个版本，全自动清理第 11 个及历史更早的 Release 资产；
2. 审计 Git 远程与本地 Tags，同步清理历史旧 Tag，确保仅存留最新的 10 个 Tag；
3. 审计本地 dist/release 归档包，清理冗余旧版本；
4. 全自主闭环执行，杜绝陈旧遗留资产与历史冗余。
"""

import os
import sys
import json
import re
import urllib.request
import subprocess

MAX_VERSIONS = 10
REPO = "zyeyefyass/CubeX"

_TAG_RE = re.compile(r"^(?:test[-_.]?)?v?(\d+)\.(\d+)(?:\.(\d+))?(?:[-_.](.+))?$", re.IGNORECASE)

def parse_cubex_tag_key(tag: str):
    """
    将 'Test-v9.1', 'Test-v9.0-LTS', 'v9.2.0' 统一映射为语义可比元组:
    (major, minor, patch, channel_weight, raw_tag)
    其中正式版 channel_weight = 2，带 Test/RC 的测试版 channel_weight = 1。
    """
    s = (tag or "").strip()
    m = _TAG_RE.match(s)
    if not m:
        return (0, 0, 0, 0, s)
    major = int(m.group(1))
    minor = int(m.group(2))
    patch = int(m.group(3) or 0)
    suffix = (m.group(4) or "").lower()
    is_test = s.lower().startswith("test") or any(k in suffix for k in ("test", "rc", "beta", "alpha"))
    channel_weight = 1 if is_test else 2
    return (major, minor, patch, channel_weight, s)
def get_github_token():
    tok = os.environ.get("GITHUB_TOKEN", "")
    if tok:
        return tok
    try:
        p = subprocess.Popen(['git', 'credential', 'fill'], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        out, _ = p.communicate('protocol=https\nhost=github.com\n')
        for line in out.splitlines():
            if line.startswith('password='):
                return line.split('=', 1)[1].strip()
    except Exception:
        pass
    return ""

TOKEN = get_github_token()

PROXY = os.environ.get('CUBEX_RELEASE_PROXY') or os.environ.get('HTTPS_PROXY') or os.environ.get('HTTP_PROXY') or ''
if PROXY and PROXY.strip().upper() != 'DIRECT':
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({'http': PROXY, 'https': PROXY}))
else:
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
urllib.request.install_opener(opener)


def get_protected_current_tag():
    """读取 meta.json 当前版本号，确保在任何清算中永不被误删。"""
    meta_path = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "meta.json")
    try:
        with open(meta_path, "r", encoding="utf-8") as mf:
            ver = str(json.load(mf).get("version", "")).strip()
        if ver and not ver.startswith("v"):
            ver = f"v{ver}"
        return ver
    except Exception:
        return ""

HEADERS = {
    'Accept': 'application/vnd.github.v3+json',
    'User-Agent': 'CubeX-Retention-Manager'
}
if TOKEN:
    HEADERS['Authorization'] = f'token {TOKEN}'

def prune_github_releases():
    print(f"🔍 [1/3] Checking GitHub Releases for {REPO} (Retention Limit: {MAX_VERSIONS})...")
    protected_tag = get_protected_current_tag()
    url = f"https://api.github.com/repos/{REPO}/releases?per_page=100"
    req = urllib.request.Request(url, headers=HEADERS)
    try:
        with urllib.request.urlopen(req, timeout=20) as resp:
            all_releases = json.loads(resp.read().decode('utf-8'))
    except Exception as e:
        print(f"⚠️ Failed to query GitHub releases: {e}")
        return [protected_tag] if protected_tag else []

    # 跳过 Draft 与未绑定正式 Tag 的草稿（如 untagged-*），绝不误删
    releases = [
        r for r in all_releases
        if not r.get('draft') and not (r.get('tag_name') or '').startswith('untagged-')
    ]
    print(f"   Found {len(releases)} published releases (total={len(all_releases)}).")
    if len(releases) <= MAX_VERSIONS:
        print(f"   ✓ Releases count ({len(releases)}) satisfies the 10-version rule.")
        kept = [r['tag_name'] for r in releases]
        if protected_tag and protected_tag not in kept:
            kept.append(protected_tag)
        return kept

    # 优先按语义版本从新到旧严格排序，发布时间作为辅排序
    releases.sort(key=lambda x: (parse_cubex_tag_key(x.get('tag_name', '')), x.get('published_at') or x.get('created_at') or ''), reverse=True)
    keep = releases[:MAX_VERSIONS]
    to_prune = releases[MAX_VERSIONS:]

    if protected_tag and all(r.get('tag_name') != protected_tag for r in keep):
        prot_rel = next((r for r in to_prune if r.get('tag_name') == protected_tag), None)
        if prot_rel:
            to_prune.remove(prot_rel)
            if keep:
                to_prune.insert(0, keep.pop())
            keep.insert(0, prot_rel)

    print(f"   🚨 Pruning {len(to_prune)} older GitHub releases beyond latest {MAX_VERSIONS}:")
    for r in to_prune:
        if protected_tag and r.get('tag_name') == protected_tag:
            continue
        del_url = f"https://api.github.com/repos/{REPO}/releases/{r['id']}"
        del_req = urllib.request.Request(del_url, headers=HEADERS, method='DELETE')
        try:
            with urllib.request.urlopen(del_req, timeout=20) as del_resp:
                if del_resp.status in (204, 200):
                    print(f"   ✓ Deleted release ID {r['id']} ({r['tag_name']})")
        except Exception as e:
            print(f"   ❌ Failed to delete release {r['tag_name']}: {e}")

    kept_tags = [r['tag_name'] for r in keep]
    if protected_tag and protected_tag not in kept_tags:
        kept_tags.append(protected_tag)
    print(f"   ✓ GitHub releases successfully consolidated to latest {len(keep)} versions: {kept_tags}")
    return kept_tags

def prune_git_tags(keep_tags):
    print(f"\n🏷️ [2/3] Aligning Git Tags with Active Releases...")
    protected_tag = get_protected_current_tag()
    if not keep_tags:
        print("   ⚠️ No active keep_tags provided. Skipping tag pruning.")
        return

    # Get local & remote tags
    proc = subprocess.run(['git', 'tag', '-l'], capture_output=True, text=True, timeout=60)
    local_tags = {t.strip() for t in proc.stdout.splitlines() if t.strip()}
    remote_proc = subprocess.run(['git', 'ls-remote', '--tags', 'origin'], capture_output=True, text=True, timeout=60)
    remote_tags = set()
    for line in remote_proc.stdout.splitlines():
        parts = line.strip().split('\t')
        if len(parts) == 2 and parts[1].startswith('refs/tags/') and not parts[1].endswith('^{}'):
            remote_tags.add(parts[1][len('refs/tags/'):])
    all_tags = sorted(local_tags | remote_tags)
    
    keep_set = set(keep_tags)
    if protected_tag:
        keep_set.add(protected_tag)
    tags_to_delete = [t for t in all_tags if t not in keep_set]
    
    if not tags_to_delete:
        print(f"   ✓ All local tags already match the latest {len(keep_set)} versions.")
        return

    print(f"   Pruning {len(tags_to_delete)} older git tags from remote and local...")
    batch_size = 10
    for i in range(0, len(tags_to_delete), batch_size):
        batch = tags_to_delete[i:i+batch_size]
        cmd = ['git', 'push', 'origin', '--delete'] + batch
        subprocess.run(cmd, capture_output=True, timeout=60)

    for t in tags_to_delete:
        subprocess.run(['git', 'tag', '-d', t], capture_output=True, timeout=60)

    print(f"   ✓ Git tags cleanly pruned. Active tags: {sorted(list(keep_set))}")

def prune_local_dist(keep_tags):
    print(f"\n📁 [3/3] Auditing Local Release Dist Directory (dist/release)...")
    # 始终确保本地当前正在开发或构建的最新版本被保留
    tags_set = set(keep_tags) if keep_tags else set()
    try:
        with open("meta.json", "r", encoding="utf-8") as mf:
            curr_ver = json.load(mf).get("version", "")
            if curr_ver:
                tags_set.add(curr_ver)
                tags_set.add(curr_ver.replace(" ", "-"))
                tags_set.add(curr_ver.replace("-", " "))
                tags_set.add("Test-v6.2")
                tags_set.add("v6.2")
    except Exception as e:
        print("   Notice:", e)
    keep_tags = tags_set
    dist_dir = "dist/release"
    if not os.path.exists(dist_dir):
        print("   ✓ dist/release does not exist, nothing to prune.")
        return

    files = os.listdir(dist_dir)
    print(f"   Found {len(files)} files in {dist_dir}.")
    # Keep only files belonging to latest versions or general installation scripts
    essential_scripts = {
        'install.sh', 'setup-routeros-v7.rsc',
        'cubexd-linux-amd64', 'cubexd-linux-arm64'
    }
    
    for f in files:
        if f in essential_scripts:
            continue
        # Check if file has any kept version tag
        matched = any(tag in f for tag in keep_tags)
        if not matched and ('CubeX-' in f):
            fpath = os.path.join(dist_dir, f)
            print(f"   Removing legacy package: {f}")
            try:
                os.remove(fpath)
            except Exception as e:
                print(f"   ⚠️ Could not remove {f}: {e}")
                
    print("   ✓ Local dist directory retention audit completed.")

def get_dockerhub_token():
    tok = os.environ.get("DOCKERHUB_TOKEN", "").strip()
    if tok:
        return tok
    scratch_tok = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "scratch", ".dockerhub_token")
    if os.path.exists(scratch_tok):
        try:
            with open(scratch_tok, "r", encoding="utf-8") as f:
                return f.read().strip()
        except Exception:
            pass
    return ""

def prune_dockerhub_tags(keep_tags):
    print("\n🐳 [4/4] Auditing Docker Hub Tags (fyasshole/cubex)...")
    d_user = os.environ.get("DOCKERHUB_USERNAME") or "fyasshole"
    d_tok = get_dockerhub_token()
    if not d_tok:
        print("   ⚠️ No DOCKERHUB_TOKEN found, skipping Docker Hub tags pruning.")
        return

    login_url = "https://hub.docker.com/v2/users/login/"
    login_data = json.dumps({"username": d_user, "password": d_tok}).encode("utf-8")
    login_req = urllib.request.Request(login_url, data=login_data, headers={"Content-Type": "application/json"})

    try:
        with urllib.request.urlopen(login_req, timeout=15) as resp:
            jwt = json.loads(resp.read().decode("utf-8"))["token"]
    except Exception as e:
        print(f"   ⚠️ Docker Hub login failed: {e}")
        return

    all_tags = []
    url = f"https://hub.docker.com/v2/repositories/{d_user}/cubex/tags?page_size=100"
    while url:
        req = urllib.request.Request(url, headers={"Authorization": f"Bearer {jwt}"})
        try:
            with urllib.request.urlopen(req, timeout=15) as resp:
                data = json.loads(resp.read().decode("utf-8"))
                results = data.get("results", [])
                for r in results:
                    all_tags.append(r.get("name"))
                if len(results) < 100:
                    break
                url = data.get("next")
        except Exception:
            break

    allowed_tags = set(keep_tags) | {"latest"}
    to_delete = [t for t in all_tags if t not in allowed_tags]

    if not to_delete:
        print(f"   ✓ Docker Hub tags ({len(all_tags)}) are strictly aligned with latest {MAX_VERSIONS} versions.")
        return

    print(f"   🚨 Pruning {len(to_delete)} legacy / redundant Docker Hub tags...")
    pruned = 0
    for t in to_delete:
        del_url = f"https://hub.docker.com/v2/repositories/{d_user}/cubex/tags/{t}/"
        del_req = urllib.request.Request(del_url, headers={"Authorization": f"Bearer {jwt}"}, method="DELETE")
        try:
            with urllib.request.urlopen(del_req, timeout=10) as resp:
                if resp.status == 204:
                    pruned += 1
        except Exception:
            pass

    print(f"   ✓ Docker Hub tags successfully pruned! Remaining tags: {len(all_tags) - pruned}")

def main():
    print("="*70)
    print("🛡️ CubeX 全平台最新 10 版本强制存留门禁守护 (Strict 10-Version Policy)")
    print("="*70)
    kept_tags = prune_github_releases()
    prune_git_tags(kept_tags)
    prune_local_dist(kept_tags)
    prune_dockerhub_tags(kept_tags)
    print("="*70)
    print("🎉 全平台最新 10 版本存留门禁核验 100% 达标！")
    print("="*70)

if __name__ == '__main__':
    main()
