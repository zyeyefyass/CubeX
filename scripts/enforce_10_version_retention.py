#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
CubeX 全平台最新 1 版本强制存留门禁守护脚本 (Strict 1-Version Retention Policy)
功能：
1. 安全前置熔断保护：清理任何历史版本前，必须实查确认目标最新版 GitHub Release 已非草稿且 17 项标准资产全部上传，且 Docker Hub 对应版本 Tag 处于 active 状态；
2. 审计 GitHub Releases，仅保留最新 1 个正式版本（清理其余所有历史版本 Release 资产）；
3. 审计 Git 远程与本地 Tags，仅存留最新 1 个正式版 Tag；
4. 审计本地 dist/release 归档包与 Docker Hub 标签，Docker Hub 仅保留 latest + 当前最新版本号，彻底清理冗余旧版本。
"""

import argparse
import datetime
import os
import sys
import json
import re
import urllib.request
import subprocess

MAX_VERSIONS = 1
MIN_RELEASE_ASSETS = int(os.environ.get("CUBEX_RETENTION_MIN_ASSETS", "17"))
REPO = "zyeyefyass/CubeX"
DOCKERHUB_REPO = os.environ.get("DOCKERHUB_USERNAME") or "fyasshole"
METRICS_FILE = os.path.join(
    os.path.dirname(os.path.dirname(os.path.abspath(__file__))),
    "scratch",
    "release_download_metrics.jsonl",
)

# 可选里程碑常驻白名单（全平台统一仅保留最新 1 个正式版）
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
        'cubexd-linux-amd64', 'cubexd-linux-arm64', 'cubexd-linux-armv7'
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


def fetch_dockerhub_pull_count(d_user=None, repo="cubex", timeout=10):
    """只读查询 Docker Hub 仓库总 pull_count；网络异常或超时降级返回 None，绝不阻断清算。"""
    owner = (d_user or DOCKERHUB_REPO or "fyasshole").strip()
    url = f"https://hub.docker.com/v2/repositories/{owner}/{repo}/"
    try:
        req = urllib.request.Request(url, headers={"User-Agent": "CubeX-Retention-Manager"})
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            data = json.loads(resp.read().decode("utf-8"))
        val = data.get("pull_count")
        if val is None:
            return None
        return int(val)
    except Exception:
        return None


def build_release_metrics_record(release, dockerhub_pull_count=None, recorded_at=None):
    """从即将淘汰的 GitHub Release 对象构建单行 JSON 统计快照。"""
    ts = recorded_at or datetime.datetime.now(datetime.timezone.utc).isoformat()
    assets_out = []
    total = 0
    for asset in (release or {}).get("assets") or []:
        if not isinstance(asset, dict):
            continue
        raw_dl = asset.get("download_count")
        if raw_dl is None:
            raw_dl = asset.get("downloadCount", 0)
        try:
            dl = int(raw_dl or 0)
        except (TypeError, ValueError):
            dl = 0
        assets_out.append({
            "name": str(asset.get("name") or ""),
            "downloadCount": dl,
        })
        total += dl
    return {
        "tag_name": str((release or {}).get("tag_name") or ""),
        "release_id": (release or {}).get("id"),
        "published_at": str((release or {}).get("published_at") or (release or {}).get("created_at") or ""),
        "recorded_at": ts,
        "assets": assets_out,
        "total_downloads": total,
        "dockerhub_pull_count": dockerhub_pull_count,
    }


def append_release_metrics(record, metrics_path=METRICS_FILE):
    """自动创建父目录并以 UTF-8 单行 JSONL 追加写入历史下载量台账。"""
    parent = os.path.dirname(os.path.abspath(metrics_path))
    if parent:
        os.makedirs(parent, exist_ok=True)
    line = json.dumps(record, ensure_ascii=False, separators=(",", ":")) + "\n"
    with open(metrics_path, "a", encoding="utf-8", newline="\n") as f:
        f.write(line)


def prune_github_releases(dry_run=False, metrics_path=METRICS_FILE):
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
    published_count = len(keep) + len(to_prune)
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
    prune_targets = [r for r in to_prune if r.get('tag_name') not in pinned]
    dockerhub_pull_count = None
    if not dry_run and prune_targets:
        dockerhub_pull_count = fetch_dockerhub_pull_count()
        print(f"   📊 Docker Hub pull_count snapshot: {dockerhub_pull_count if dockerhub_pull_count is not None else 'null (degraded)'}")

    for r in prune_targets:
        if dry_run:
            preview = build_release_metrics_record(r, dockerhub_pull_count=None)
            print(f"   [DRY-RUN] Would archive metrics ({preview['total_downloads']} downloads) and delete release ID {r['id']} ({r['tag_name']})")
            continue
        try:
            record = build_release_metrics_record(r, dockerhub_pull_count=dockerhub_pull_count)
            append_release_metrics(record, metrics_path=metrics_path)
            print(f"   📊 Archived download metrics for {r['tag_name']} (total={record['total_downloads']}, assets={len(record['assets'])}) -> {metrics_path}")
        except Exception as e:
            print(f"   ⚠️ Failed to archive download metrics for {r['tag_name']} (continuing deletion): {e}")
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
    tag_errors = []
    batch_size = 10
    for i in range(0, len(tags_to_delete), batch_size):
        batch = tags_to_delete[i:i+batch_size]
        cmd = ['git', 'push', 'origin', '--delete'] + batch
        push_res = subprocess.run(cmd, capture_output=True, text=True, timeout=60)
        if push_res.returncode != 0:
            err_detail = (push_res.stderr or push_res.stdout or "").strip()
            tag_errors.append(f"remote delete {batch} failed (rc={push_res.returncode}): {err_detail}")

    for t in tags_to_delete:
        if t in local_tags:
            del_res = subprocess.run(['git', 'tag', '-d', t], capture_output=True, text=True, timeout=60)
            if del_res.returncode != 0:
                err_detail = (del_res.stderr or del_res.stdout or "").strip()
                tag_errors.append(f"local delete {t} failed (rc={del_res.returncode}): {err_detail}")

    if tag_errors:
        for err in tag_errors:
            print(f"   ⚠️ {err}")
        raise RuntimeError(f"Git tag cleanup encountered {len(tag_errors)} failure(s)")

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

def verify_latest_release_ready(all_releases, expected_tag="", min_assets=MIN_RELEASE_ASSETS):
    """
    安全前置熔断保护（GitHub Release 维度）：
    删除任何历史版本前，确认最新已发布版本：
    1. 存在且非 draft（draft == False）；
    2. 如指定 expected_tag（来自 meta.json 当前目标版本），最新正式版 tag 必须匹配；
    3. 已上传资产数 >= min_assets（默认 17 项标准资产且 state == "uploaded"）。
    返回 (ready: bool, latest_tag: str, reason: str)。
    """
    published = [
        r for r in (all_releases or [])
        if not r.get('draft') and not (r.get('tag_name') or '').startswith('untagged-')
    ]
    if not published:
        return False, "", "GitHub Releases 中未找到任何已发布（draft=false）的正式版本"

    published.sort(
        key=lambda x: (parse_cubex_tag_key(x.get('tag_name', '')), x.get('published_at') or x.get('created_at') or ''),
        reverse=True,
    )
    latest = published[0]
    latest_tag = (latest.get('tag_name') or '').strip()
    if expected_tag and latest_tag != expected_tag:
        return False, latest_tag, f"最新已发布 Release ({latest_tag}) 与本地当前目标版本 ({expected_tag}) 不一致，拒绝提前清算"

    assets = latest.get('assets') or []
    uploaded_assets = [a for a in assets if str(a.get('state') or 'uploaded').lower() == 'uploaded']
    if len(uploaded_assets) < min_assets:
        return False, latest_tag, f"最新 Release ({latest_tag}) 仅就绪 {len(uploaded_assets)}/{min_assets} 项资产，尚未完整上传"

    return True, latest_tag, f"GitHub Release {latest_tag} 已正式发布且 {len(uploaded_assets)}/{min_assets} 项资产完整就绪"


def verify_dockerhub_tag_active(tag_records, target_tag):
    """
    安全前置熔断保护（Docker Hub 维度）：
    确认 Docker Hub 仓库中目标版本 Tag（如 v10.2.6）已存在且 tag_status == 'active'。
    """
    if not target_tag:
        return False, "未指定目标版本 Tag，无法校验 Docker Hub 就绪状态"
    for item in (tag_records or []):
        if (item.get('name') or '').strip() == target_tag:
            status = str(item.get('tag_status') or '').strip().lower()
            images = item.get('images') or []
            if status == 'active' or (status == '' and len(images) > 0):
                return True, f"Docker Hub Tag {target_tag} 状态为 active (images={len(images)})"
            return False, f"Docker Hub Tag {target_tag} 状态异常: tag_status={status or 'unknown'}"
    return False, f"Docker Hub 尚未检测到目标版本 Tag {target_tag}"


def query_dockerhub_tag_records(d_user="fyasshole", jwt=""):
    """分页查询 Docker Hub 仓库全部 Tag 记录（公开仓库无 JWT 亦可读校验）。"""
    records = []
    url = f"https://hub.docker.com/v2/repositories/{d_user}/cubex/tags?page_size=100"
    headers = {"Authorization": f"Bearer {jwt}"} if jwt else {}
    while url:
        req = urllib.request.Request(url, headers=headers)
        with urllib.request.urlopen(req, timeout=15) as resp:
            data = json.loads(resp.read().decode("utf-8"))
            results = data.get("results", [])
            records.extend(results)
            if len(results) < 100:
                break
            url = data.get("next")
    return records


def run_readiness_fuse(expected_tag="", min_assets=MIN_RELEASE_ASSETS):
    """执行双端前置熔断校验；任一未就绪立即阻断全部删除动作。"""
    print(f"\n🔒 [PRE-FLIGHT FUSE] Verifying target release readiness (expected={expected_tag or 'latest'}, min_assets={min_assets})...")
    all_releases = fetch_github_releases()
    gh_ok, latest_tag, gh_reason = verify_latest_release_ready(all_releases, expected_tag=expected_tag, min_assets=min_assets)
    print(f"   GitHub: {'PASS' if gh_ok else 'BLOCKED'} - {gh_reason}")
    if not gh_ok:
        return False, latest_tag, gh_reason

    d_user = os.environ.get("DOCKERHUB_USERNAME") or "fyasshole"
    jwt = ""
    d_tok = get_dockerhub_token()
    if d_tok:
        try:
            login_url = "https://hub.docker.com/v2/users/login/"
            login_data = json.dumps({"username": d_user, "password": d_tok}).encode("utf-8")
            login_req = urllib.request.Request(login_url, data=login_data, headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(login_req, timeout=15) as resp:
                jwt = json.loads(resp.read().decode("utf-8"))["token"]
        except Exception as e:
            return False, latest_tag, f"Docker Hub 登录校验失败: {e}"

    try:
        dh_records = query_dockerhub_tag_records(d_user=d_user, jwt=jwt)
    except Exception as e:
        return False, latest_tag, f"Docker Hub Tag 查询失败: {e}"

    dh_ok, dh_reason = verify_dockerhub_tag_active(dh_records, latest_tag)
    print(f"   DockerHub: {'PASS' if dh_ok else 'BLOCKED'} - {dh_reason}")
    if not dh_ok:
        return False, latest_tag, dh_reason

    return True, latest_tag, "双端前置熔断校验全部通过，准予执行旧版本清算"


def plan_dockerhub_only_kept_tags(all_releases, pinned_tags=None, max_versions=MAX_VERSIONS):
    """计算 --dockerhub-only 模式下应保留的 Docker Hub 版本标签列表（与全量模式保留语义一致：最新 max_versions + pinned）。"""
    pinned = set(pinned_tags) if pinned_tags is not None else get_pinned_tags()
    keep_rels, _, _ = plan_release_retention(all_releases, max_versions=max_versions, pinned_tags=pinned)
    kept_tags = []
    for r in keep_rels:
        t = r.get("tag_name")
        if t and t not in kept_tags:
            kept_tags.append(t)
    for p in sorted(pinned):
        if p and p not in kept_tags:
            kept_tags.append(p)
    return kept_tags


def main():
    parser = argparse.ArgumentParser(description="CubeX Strict 1-Version Retention Guard")
    parser.add_argument("--dry-run", action="store_true", help="只读预演：打印保留、熔断状态与拟删除列表，不执行任何删除操作")
    parser.add_argument("--dockerhub-only", action="store_true", help="仅按 GitHub Releases 最新 1 版本同步清理 Docker Hub 历史标签")
    parser.add_argument("--skip-readiness-guard", action="store_true", help="仅限紧急修复/测试：跳过最新版 17 资产与 Docker Hub active 前置熔断校验")
    args = parser.parse_args()

    print("="*70)
    print(f"🛡️ CubeX 全平台最新 {MAX_VERSIONS} 版本存留门禁守护")
    if args.dry_run:
        print("   [MODE: DRY-RUN 只读预演，绝不执行任何删除]")
    print("="*70)

    expected_tag = get_protected_current_tag()
    if not args.skip_readiness_guard:
        try:
            fused_ok, _, fuse_reason = run_readiness_fuse(expected_tag=expected_tag, min_assets=MIN_RELEASE_ASSETS)
        except Exception as e:
            fused_ok, fuse_reason = False, f"前置熔断校验异常: {e}"
        if not fused_ok:
            print(f"\n🛑 [FUSE TRIGGERED] 安全前置熔断已拦截清算操作，未删除任何历史版本！原因: {fuse_reason}")
            if not args.dry_run:
                sys.exit(2)

    if args.dockerhub_only:
        all_releases = fetch_github_releases()
        kept_tags = plan_dockerhub_only_kept_tags(all_releases, max_versions=MAX_VERSIONS)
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
