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


if __name__ == "__main__":
    unittest.main()
