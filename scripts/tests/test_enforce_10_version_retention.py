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


def _rel(rid: int, tag: str, draft: bool = False, published_at: str = "2026-12-01T00:00:00Z"):
    return {
        "id": rid,
        "tag_name": tag,
        "draft": draft,
        "published_at": published_at,
        "created_at": published_at,
    }


class TestMilestoneRetention(unittest.TestCase):
    def test_v10_0_is_pinned_by_default(self):
        self.assertIn("v10.0", ret.PINNED_RELEASES)
        self.assertIn("v10.0", ret.get_pinned_tags())

    def test_v10_0_is_skipped_when_15_newer_releases_exist(self):
        releases = [_rel(1, "v9.999"), _rel(2, "v10.0")]
        for i in range(1, 16):
            releases.append(_rel(100 + i, f"v10.{i}"))

        keep, to_prune, skipped = ret.plan_release_retention(
            releases, max_versions=10, pinned_tags=ret.PINNED_RELEASES
        )
        keep_tags = {r["tag_name"] for r in keep}
        prune_tags = {r["tag_name"] for r in to_prune}
        skipped_tags = {r["tag_name"] for r in skipped}

        # Latest 10 (v10.15..v10.6) + pinned v10.0
        for i in range(6, 16):
            self.assertIn(f"v10.{i}", keep_tags)
        self.assertIn("v10.0", keep_tags)
        self.assertIn("v10.0", skipped_tags)
        self.assertNotIn("v10.0", prune_tags)

        # Older non-pinned releases are pruned
        for i in range(1, 6):
            self.assertIn(f"v10.{i}", prune_tags)
        self.assertIn("v9.999", prune_tags)

    def test_today_11_releases_prunes_only_oldest(self):
        tags = [
            "v10.0", "v9.999", "v9.998", "v9.997", "v9.995",
            "v9.994", "v9.993", "v9.992", "v9.991", "v9.99", "v9.98",
        ]
        releases = [_rel(i + 1, t) for i, t in enumerate(tags)]
        keep, to_prune, skipped = ret.plan_release_retention(
            releases, max_versions=10, pinned_tags=ret.PINNED_RELEASES
        )
        self.assertEqual([r["tag_name"] for r in to_prune], ["v9.98"])
        self.assertEqual(skipped, [])
        self.assertIn("v10.0", {r["tag_name"] for r in keep})

    def test_drafts_and_untagged_are_never_pruned(self):
        releases = [_rel(900, "untagged-abc123", draft=True), _rel(901, "v10.0", draft=True)]
        for i in range(1, 13):
            releases.append(_rel(i, f"v10.{i}"))

        _, to_prune, _ = ret.plan_release_retention(
            releases, max_versions=10, pinned_tags=ret.PINNED_RELEASES
        )
        prune_tags = {r["tag_name"] for r in to_prune}
        self.assertNotIn("untagged-abc123", prune_tags)
        self.assertNotIn("v10.0", prune_tags)
        self.assertEqual(prune_tags, {"v10.1", "v10.2"})

    def test_git_dockerhub_and_local_dist_protect_v10_0(self):
        # Even if keep_tags omits v10.0, pinned_tags protects it everywhere
        git_del, keep_set = ret.plan_git_tags_to_delete(
            ["v10.0", "v10.1", "v9.98"], keep_tags=["v10.1"], pinned_tags=ret.PINNED_RELEASES
        )
        self.assertEqual(git_del, ["v9.98"])
        self.assertIn("v10.0", keep_set)

        dh_del = ret.plan_dockerhub_tags_to_delete(
            ["latest", "v10.0", "v10.1", "v9.98"], keep_tags=["v10.1"], pinned_tags=ret.PINNED_RELEASES
        )
        self.assertEqual(dh_del, ["v9.98"])

        dist_del = ret.plan_local_dist_to_delete(
            [
                "CubeX-v10.0-linux-amd64.zip",
                "cubex_fnos_v10.0_amd64.fpk",
                "CubeX-v9.98-linux-amd64.zip",
                "install.sh",
            ],
            keep_tags=["v10.1"],
            pinned_tags=ret.PINNED_RELEASES,
        )
        self.assertEqual(dist_del, ["CubeX-v9.98-linux-amd64.zip"])


if __name__ == "__main__":
    unittest.main()
