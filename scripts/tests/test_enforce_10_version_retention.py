#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Unit tests for scripts/enforce_10_version_retention.py milestone pinning."""

import os
import sys
import unittest

SCRIPT_DIR = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if SCRIPT_DIR not in sys.path:
    sys.path.insert(0, SCRIPT_DIR)

import enforce_10_version_retention as ret  # noqa: E402


def _rel(rid: int, tag: str, draft: bool = False, published_at: str = "2026-12-01T00:00:00Z", asset_count: int = 17):
    return {
        "id": rid,
        "tag_name": tag,
        "draft": draft,
        "published_at": published_at,
        "created_at": published_at,
        "assets": [{"name": f"asset-{k}", "state": "uploaded"} for k in range(asset_count)],
    }


class TestRetentionPolicy(unittest.TestCase):
    def test_default_max_versions_is_one_and_no_default_pinned(self):
        self.assertEqual(ret.MAX_VERSIONS, 1)
        self.assertEqual(ret.MIN_RELEASE_ASSETS, 17)
        self.assertEqual(ret.PINNED_RELEASES, frozenset())

    def test_keep_latest_one_release_by_default(self):
        tags = ["v10.2.6", "v10.2.5", "v10.2.4", "v10.2.3", "v10.2.2", "v10.2.1"]
        releases = [_rel(i + 1, t) for i, t in enumerate(tags)]
        keep, to_prune, skipped = ret.plan_release_retention(
            releases, max_versions=ret.MAX_VERSIONS, pinned_tags=ret.PINNED_RELEASES
        )
        self.assertEqual([r["tag_name"] for r in keep], ["v10.2.6"])
        self.assertEqual([r["tag_name"] for r in to_prune], ["v10.2.5", "v10.2.4", "v10.2.3", "v10.2.2", "v10.2.1"])
        self.assertEqual(skipped, [])

    def test_readiness_fuse_blocks_incomplete_release_or_inactive_dockerhub(self):
        # 1. Draft ignored / mismatch expected tag blocks
        ok, _, _ = ret.verify_latest_release_ready(
            [_rel(1, "v10.2.6", draft=True, asset_count=17), _rel(2, "v10.2.5", draft=False, asset_count=17)],
            expected_tag="v10.2.6",
            min_assets=17,
        )
        self.assertFalse(ok)

        # 2. Fewer than 17 uploaded assets blocks
        ok, _, _ = ret.verify_latest_release_ready(
            [_rel(1, "v10.2.6", draft=False, asset_count=12)],
            expected_tag="v10.2.6",
            min_assets=17,
        )
        self.assertFalse(ok)

        # 3. Complete 17 uploaded assets + non-draft passes
        ok, tag, _ = ret.verify_latest_release_ready(
            [_rel(1, "v10.2.6", draft=False, asset_count=17)],
            expected_tag="v10.2.6",
            min_assets=17,
        )
        self.assertTrue(ok)
        self.assertEqual(tag, "v10.2.6")

        # 4. Docker Hub tag must exist and be active
        dh_fail, _ = ret.verify_dockerhub_tag_active([{"name": "latest", "tag_status": "active"}], "v10.2.6")
        self.assertFalse(dh_fail)
        dh_inactive, _ = ret.verify_dockerhub_tag_active([{"name": "v10.2.6", "tag_status": "inactive"}], "v10.2.6")
        self.assertFalse(dh_inactive)
        dh_pass, _ = ret.verify_dockerhub_tag_active(
            [{"name": "latest", "tag_status": "active"}, {"name": "v10.2.6", "tag_status": "active"}],
            "v10.2.6",
        )
        self.assertTrue(dh_pass)

    def test_explicit_pinned_tag_is_skipped_when_beyond_limit(self):
        releases = [_rel(1, "v9.999"), _rel(2, "v10.0")]
        for i in range(1, 10):
            releases.append(_rel(100 + i, f"v10.{i}"))

        pinned = {"v10.0"}
        keep, to_prune, skipped = ret.plan_release_retention(
            releases, max_versions=ret.MAX_VERSIONS, pinned_tags=pinned
        )
        keep_tags = {r["tag_name"] for r in keep}
        prune_tags = {r["tag_name"] for r in to_prune}
        skipped_tags = {r["tag_name"] for r in skipped}

        self.assertIn("v10.9", keep_tags)
        self.assertIn("v10.0", keep_tags)
        self.assertIn("v10.0", skipped_tags)
        self.assertNotIn("v10.0", prune_tags)

    def test_drafts_and_untagged_are_never_pruned(self):
        releases = [_rel(900, "untagged-abc123", draft=True), _rel(901, "v10.0.4", draft=True)]
        for i in range(1, 4):
            releases.append(_rel(i, f"v10.{i}"))

        _, to_prune, _ = ret.plan_release_retention(
            releases, max_versions=1, pinned_tags=frozenset()
        )
        prune_tags = {r["tag_name"] for r in to_prune}
        self.assertNotIn("untagged-abc123", prune_tags)
        self.assertNotIn("v10.0.4", prune_tags)
        self.assertEqual(prune_tags, {"v10.1", "v10.2"})

    def test_git_dockerhub_and_local_dist_prune_old_tags(self):
        git_del, keep_set = ret.plan_git_tags_to_delete(
            ["v10.0", "v10.1", "v9.98"], keep_tags=["v10.1"], pinned_tags=frozenset()
        )
        self.assertEqual(git_del, ["v10.0", "v9.98"])
        self.assertEqual(keep_set, {"v10.1"})

        dh_del = ret.plan_dockerhub_tags_to_delete(
            ["latest", "v10.0", "v10.1", "v9.98"], keep_tags=["v10.1"], pinned_tags=frozenset()
        )
        self.assertEqual(dh_del, ["v10.0", "v9.98"])

        dist_del = ret.plan_local_dist_to_delete(
            [
                "CubeX-v10.0-linux-amd64.zip",
                "cubex_fnos_v10.1_amd64.fpk",
                "CubeX-v9.98-linux-amd64.zip",
                "install.sh",
            ],
            keep_tags=["v10.1"],
            pinned_tags=frozenset(),
        )
        self.assertEqual(dist_del, ["CubeX-v10.0-linux-amd64.zip", "CubeX-v9.98-linux-amd64.zip"])

    def test_dockerhub_only_kept_tags_preserves_pinned_and_latest(self):
        releases = [_rel(1, "v10.2.6"), _rel(2, "v10.2.5"), _rel(3, "v10.0")]
        kept = ret.plan_dockerhub_only_kept_tags(releases, pinned_tags={"v10.0", "v10.2.6"}, max_versions=1)
        self.assertEqual(kept[0], "v10.2.6")
        self.assertIn("v10.0", kept)
        self.assertNotIn("v10.2.5", kept)

    def test_prune_git_tags_raises_on_subprocess_failure(self):
        from unittest import mock

        ls_local = mock.MagicMock(returncode=0, stdout="v10.2.4\nv10.2.6\n", stderr="")
        ls_remote = mock.MagicMock(returncode=0, stdout="aaa\trefs/tags/v10.2.4\nbbb\trefs/tags/v10.2.6\n", stderr="")
        push_fail = mock.MagicMock(returncode=1, stdout="", stderr="remote rejected")
        local_ok = mock.MagicMock(returncode=0, stdout="", stderr="")
        with mock.patch.object(ret, "get_pinned_tags", return_value=set()):
            with mock.patch("subprocess.run", side_effect=[ls_local, ls_remote, push_fail, local_ok]):
                with self.assertRaises(RuntimeError):
                    ret.prune_git_tags(keep_tags=["v10.2.6"], dry_run=False)

    def test_build_and_append_release_metrics_jsonl(self):
        import json
        import tempfile

        rel = {
            "id": 77,
            "tag_name": "v10.3.8",
            "published_at": "2027-01-01T00:00:00Z",
            "assets": [
                {"name": "cubexd-linux-amd64", "download_count": 120},
                {"name": "install.sh", "downloadCount": 45},
                {"name": "SHA256SUMS"},
            ],
        }
        rec1 = ret.build_release_metrics_record(rel, dockerhub_pull_count=9001, recorded_at="2027-01-02T00:00:00+00:00")
        rec2 = ret.build_release_metrics_record(
            {**rel, "id": 78, "tag_name": "v10.3.9"},
            dockerhub_pull_count=None,
            recorded_at="2027-01-03T00:00:00+00:00",
        )
        self.assertEqual(rec1["total_downloads"], 165)
        self.assertEqual(rec1["dockerhub_pull_count"], 9001)
        self.assertEqual(rec1["assets"][0], {"name": "cubexd-linux-amd64", "downloadCount": 120})
        self.assertEqual(rec1["assets"][1], {"name": "install.sh", "downloadCount": 45})
        self.assertEqual(rec1["assets"][2], {"name": "SHA256SUMS", "downloadCount": 0})
        self.assertIsNone(rec2["dockerhub_pull_count"])

        with tempfile.TemporaryDirectory() as tmp:
            metrics_path = os.path.join(tmp, "nested", "release_download_metrics.jsonl")
            ret.append_release_metrics(rec1, metrics_path=metrics_path)
            ret.append_release_metrics(rec2, metrics_path=metrics_path)
            with open(metrics_path, "r", encoding="utf-8") as f:
                lines = [ln.strip() for ln in f if ln.strip()]
            self.assertEqual(len(lines), 2)
            parsed1 = json.loads(lines[0])
            parsed2 = json.loads(lines[1])
            self.assertEqual(parsed1["tag_name"], "v10.3.8")
            self.assertEqual(parsed1["total_downloads"], 165)
            self.assertEqual(parsed2["tag_name"], "v10.3.9")
            self.assertIsNone(parsed2["dockerhub_pull_count"])

    def test_fetch_dockerhub_pull_count_degrades_on_timeout(self):
        import io
        import json
        from unittest import mock

        resp_ok = mock.MagicMock()
        resp_ok.__enter__.return_value = io.BytesIO(json.dumps({"pull_count": 4321}).encode("utf-8"))
        with mock.patch("urllib.request.urlopen", return_value=resp_ok):
            self.assertEqual(ret.fetch_dockerhub_pull_count(d_user="fyasshole", timeout=2), 4321)

        with mock.patch("urllib.request.urlopen", side_effect=TimeoutError("timed out")):
            self.assertIsNone(ret.fetch_dockerhub_pull_count(d_user="fyasshole", timeout=2))

    def test_prune_archives_metrics_even_when_dockerhub_times_out(self):
        import io
        import json
        import tempfile
        from unittest import mock

        releases = [
            {
                "id": 200,
                "tag_name": "v10.4.0",
                "draft": False,
                "published_at": "2027-01-02T00:00:00Z",
                "assets": [{"name": "a", "state": "uploaded", "download_count": 10}],
            },
            {
                "id": 199,
                "tag_name": "v10.3.8",
                "draft": False,
                "published_at": "2027-01-01T00:00:00Z",
                "assets": [
                    {"name": "cubexd-linux-amd64", "state": "uploaded", "download_count": 300},
                    {"name": "install.sh", "state": "uploaded", "downloadCount": 25},
                ],
            },
        ]
        events = []

        def fake_urlopen(req, timeout=20):
            url = req.full_url if hasattr(req, "full_url") else str(req)
            method = req.get_method() if hasattr(req, "get_method") else "GET"
            events.append((method, url))
            if method == "GET" and "api.github.com/repos/" in url:
                m = mock.MagicMock()
                m.__enter__.return_value = io.BytesIO(json.dumps(releases).encode("utf-8"))
                return m
            if "hub.docker.com/v2/repositories/" in url:
                raise TimeoutError("docker hub unreachable")
            if method == "DELETE" and url.endswith("/releases/199"):
                m = mock.MagicMock()
                m.__enter__.return_value = mock.MagicMock(status=204)
                return m
            raise AssertionError(f"unexpected urlopen: {method} {url}")

        with tempfile.TemporaryDirectory() as tmp:
            metrics_path = os.path.join(tmp, "metrics.jsonl")
            with mock.patch.object(ret, "get_pinned_tags", return_value={"v10.4.0"}):
                with mock.patch("urllib.request.urlopen", side_effect=fake_urlopen):
                    kept = ret.prune_github_releases(dry_run=False, metrics_path=metrics_path)
            self.assertEqual(kept, ["v10.4.0"])
            self.assertTrue(os.path.exists(metrics_path))
            with open(metrics_path, "r", encoding="utf-8") as f:
                saved = [json.loads(ln) for ln in f if ln.strip()]
            self.assertEqual(len(saved), 1)
            self.assertEqual(saved[0]["tag_name"], "v10.3.8")
            self.assertEqual(saved[0]["total_downloads"], 325)
            self.assertIsNone(saved[0]["dockerhub_pull_count"])
            self.assertIn(("DELETE", f"https://api.github.com/repos/{ret.REPO}/releases/199"), events)

        with tempfile.TemporaryDirectory() as tmp:
            dry_metrics = os.path.join(tmp, "dry.jsonl")
            with mock.patch.object(ret, "get_pinned_tags", return_value={"v10.4.0"}):
                with mock.patch("urllib.request.urlopen", side_effect=fake_urlopen):
                    ret.prune_github_releases(dry_run=True, metrics_path=dry_metrics)
            self.assertFalse(os.path.exists(dry_metrics))


if __name__ == "__main__":
    unittest.main()
