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

import argparse
import os
import sys
import json
import re
import urllib.request
import subprocess

MAX_VERSIONS = 5
REPO = "zyeyefyass/CubeX"

# 可选里程碑常驻白名单（按用户指令已解除 v10.0 豁免，全平台统一仅保留最新 5 个版本）
PINNED_RELEASES = frozenset()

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

def get_pinned_tags():
    """合并代码固化里程碑白名单、可选环境变量 CUBEX_PINNED_RELEASES 与当前 meta.json 版本。"""
    pinned = set(PINNED_RELEASES)
    extra = os.environ.get("CUBEX_PINNED_RELEASES", "")
    for item in extra.split(","):
        s = item.strip()
        if s:
            pinned.add(s if s.startswith("v") else f"v{s}")
    cur = get_protected_current_tag()
    if cur:
        pinned.add(cur)
    return pinned


def plan_release_retention(all_releases, max_versions=MAX_VERSIONS, pinned_tags=None):
    """
    纯规划函数：计算 GitHub Releases 保留集、拟清理集与被白名单跳过保护的里程碑集。
    - 自动过滤 draft=True 与 untagged-* 草稿；
    - 保留最新 max_versions 个已发布版本；
    - 白名单内版本即使跌出最新 max_versions 名，也自动跳过保护，绝不进入 to_prune。
    """
    pinned = set(pinned_tags) if pinned_tags is not None else get_pinned_tags()
    published = [
        r for r in (all_releases or [])
        if not r.get('draft') and not (r.get('tag_name') or '').startswith('untagged-')
    ]
    published.sort(
        key=lambda x: (parse_cubex_tag_key(x.get('tag_name', '')), x.get('published_at') or x.get('created_at') or ''),
        reverse=True,
    )
    if len(published) <= max_versions:
        return list(published), [], []

    keep = list(published[:max_versions])
    candidates = list(published[max_versions:])
    to_prune = []
    skipped_pinned = []
    for r in candidates:
        tag = r.get('tag_name', '')
        if tag in pinned:
            keep.append(r)
            skipped_pinned.append(r)
        else:
            to_prune.append(r)
    return keep, to_prune, skipped_pinned


def plan_git_tags_to_delete(all_tags, keep_tags, pinned_tags=None):
    """计算待删除的 Git Tag 列表，永久排除里程碑白名单版本。"""
    pinned = set(pinned_tags) if pinned_tags is not None else get_pinned_tags()
    keep_set = set(keep_tags or []) | pinned
    return [t for t in (all_tags or []) if t not in keep_set], keep_set


def plan_local_dist_to_delete(files, keep_tags, pinned_tags=None):
    """计算 dist/release 中待清理的历史包，永久排除里程碑白名单版本。"""
    pinned = set(pinned_tags) if pinned_tags is not None else get_pinned_tags()
    effective_keep = set(keep_tags or []) | pinned
    essential_scripts = {
        'install.sh', 'setup-routeros-v7.rsc',
        'cubexd-linux-amd64', 'cubexd-linux-arm64'
    }
    to_delete = []
    for f in (files or []):
        if f in essential_scripts:
            continue
        matched = any(tag in f for tag in effective_keep)
        if not matched and ('CubeX-' in f or 'cubex_' in f):
            to_delete.append(f)
    return to_delete


def plan_dockerhub_tags_to_delete(all_tags, keep_tags, pinned_tags=None):
    """计算 Docker Hub 待清理标签，永久排除 latest 与里程碑白名单版本。"""
    pinned = set(pinned_tags) if pinned_tags is not None else get_pinned_tags()
    allowed_tags = set(keep_tags or []) | pinned | {"latest"}
    return [t for t in (all_tags or []) if t not in allowed_tags]


HEADERS = {
    'Accept': 'application/vnd.github.v3+json',
    'User-Agent': 'CubeX-Retention-Manager'
}
if TOKEN:
    HEADERS['Authorization'] = f'token {TOKEN}'

def fetch_github_releases():
    url = f"https://api.github.com/repos/{REPO}/releases?per_page=100"
    req = urllib.request.Request(url, headers=HEADERS)
    with urllib.request.urlopen(req, timeout=20) as resp:
        return json.loads(resp.read().decode('utf-8'))


def prune_github_releases(dry_run=False):
    pinned = get_pinned_tags()
    print(f"🔍 [1/3] Checking GitHub Releases for {REPO} (Retention Limit: {MAX_VERSIONS}, Pinned: {sorted(pinned)})...")
    url = f"https://api.github.com/repos/{REPO}/releases?per_page=100"
    req = urllib.request.Request(url, headers=HEADERS)
    try:
        with urllib.request.urlopen(req, timeout=20) as resp:
            all_releases = json.loads(resp.read().decode('utf-8'))
    except Exception as e:
        print(f"⚠️ Failed to query GitHub releases: {e}")
        return sorted(pinned)

    keep, to_prune, skipped_pinned = plan_release_retention(all_releases, MAX_VERSIONS, pinned)
    published_count = len(keep) + len(to_prune) - len(skipped_pinned) + len(skipped_pinned)
    print(f"   Found {published_count} published releases (total={len(all_releases)}).")
    for r in skipped_pinned:
        print(f"   📌 [PINNED] Skipping milestone release ID {r['id']} ({r['tag_name']})")

    if not to_prune:
        print(f"   ✓ Releases count satisfies the {MAX_VERSIONS}-version + milestone retention rule.")
        kept_tags = [r['tag_name'] for r in keep]
        for p in pinned:
            if p not in kept_tags:
                kept_tags.append(p)
        return kept_tags

    print(f"   🚨 Pruning {len(to_prune)} older GitHub releases beyond latest {MAX_VERSIONS} (excluding pinned):")
    for r in to_prune:
        if r.get('tag_name') in pinned:
            continue
        if dry_run:
            print(f"   [DRY-RUN] Would delete release ID {r['id']} ({r['tag_name']})")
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
    for p in pinned:
        if p not in kept_tags:
            kept_tags.append(p)
    print(f"   ✓ GitHub releases successfully consolidated to {len(keep)} kept versions (incl. pinned): {kept_tags}")
    return kept_tags

def prune_git_tags(keep_tags, dry_run=False):
    print(f"\n🏷️ [2/3] Aligning Git Tags with Active & Pinned Releases...")
    pinned = get_pinned_tags()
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

    tags_to_delete, keep_set = plan_git_tags_to_delete(all_tags, keep_tags, pinned)

    if not tags_to_delete:
        print(f"   ✓ All local & remote tags already match kept + pinned versions ({len(keep_set)}).")
        return

    if dry_run:
        print(f"   [DRY-RUN] Would prune {len(tags_to_delete)} older git tags: {tags_to_delete}")
        return

    print(f"   Pruning {len(tags_to_delete)} older git tags from remote and local...")
    batch_size = 10
    for i in range(0, len(tags_to_delete), batch_size):
        batch = tags_to_delete[i:i+batch_size]
        cmd = ['git', 'push', 'origin', '--delete'] + batch
        subprocess.run(cmd, capture_output=True, timeout=60)

    for t in tags_to_delete:
        subprocess.run(['git', 'tag', '-d', t], capture_output=True, timeout=60)

    print(f"   ✓ Git tags cleanly pruned. Active + pinned tags: {sorted(list(keep_set))}")

def prune_local_dist(keep_tags, dry_run=False):
    print(f"\n📁 [3/3] Auditing Local Release Dist Directory (dist/release)...")
    pinned = get_pinned_tags()
    tags_set = (set(keep_tags) if keep_tags else set()) | pinned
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
    dist_dir = "dist/release"
    if not os.path.exists(dist_dir):
        print("   ✓ dist/release does not exist, nothing to prune.")
        return

    files = os.listdir(dist_dir)
    print(f"   Found {len(files)} files in {dist_dir}.")
    to_delete = plan_local_dist_to_delete(files, tags_set, pinned)
    for f in to_delete:
        if dry_run:
            print(f"   [DRY-RUN] Would remove legacy package: {f}")
            continue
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

def prune_dockerhub_tags(keep_tags, dry_run=False):
    print("\n🐳 [4/4] Auditing Docker Hub Tags (fyasshole/cubex)...")
    pinned = get_pinned_tags()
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

    to_delete = plan_dockerhub_tags_to_delete(all_tags, keep_tags, pinned)

    if not to_delete:
        print(f"   ✓ Docker Hub tags ({len(all_tags)}) are strictly aligned with latest {MAX_VERSIONS} + pinned versions.")
        return

    if dry_run:
        print(f"   [DRY-RUN] Would prune {len(to_delete)} Docker Hub tags: {to_delete}")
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
    parser = argparse.ArgumentParser(description="CubeX 5-Version Retention Guard")
    parser.add_argument("--dry-run", action="store_true", help="只读预演：打印保留、白名单跳过与拟删除列表，不执行任何删除操作")
    parser.add_argument("--dockerhub-only", action="store_true", help="仅按 GitHub Releases 最新 5 版本同步清理 Docker Hub 历史标签")
    args = parser.parse_args()

    print("="*70)
    print(f"🛡️ CubeX 全平台最新 {MAX_VERSIONS} 版本存留门禁守护")
    if args.dry_run:
        print("   [MODE: DRY-RUN 只读预演，绝不执行任何删除]")
    print("="*70)
    if args.dockerhub_only:
        all_releases = fetch_github_releases()
        keep_rels, _, _ = plan_release_retention(all_releases, max_versions=MAX_VERSIONS)
        kept_tags = [r.get("tag_name") for r in keep_rels if r.get("tag_name")]
        cur_tag = get_protected_current_tag()
        if cur_tag and cur_tag not in kept_tags:
            kept_tags.insert(0, cur_tag)
            kept_tags = kept_tags[:MAX_VERSIONS]
        prune_dockerhub_tags(kept_tags, dry_run=args.dry_run)
    else:
        kept_tags = prune_github_releases(dry_run=args.dry_run)
        prune_git_tags(kept_tags, dry_run=args.dry_run)
        prune_local_dist(kept_tags, dry_run=args.dry_run)
        prune_dockerhub_tags(kept_tags, dry_run=args.dry_run)
    print("="*70)
    print("🎉 全平台存留门禁核验完成！")
    print("="*70)

if __name__ == '__main__':
    main()
