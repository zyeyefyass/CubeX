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


class TestRetentionPolicy(unittest.TestCase):
    def test_default_max_versions_is_five_and_no_default_pinned(self):
        self.assertEqual(ret.MAX_VERSIONS, 5)
        self.assertEqual(ret.PINNED_RELEASES, frozenset())

    def test_keep_latest_five_releases_by_default(self):
        tags = ["v10.0.4", "v10.0.3", "v10.0.2", "v10.0.1", "v10.0", "v9.999", "v9.998"]
        releases = [_rel(i + 1, t) for i, t in enumerate(tags)]
        keep, to_prune, skipped = ret.plan_release_retention(
            releases, max_versions=ret.MAX_VERSIONS, pinned_tags=ret.PINNED_RELEASES
        )
        self.assertEqual([r["tag_name"] for r in keep], ["v10.0.4", "v10.0.3", "v10.0.2", "v10.0.1", "v10.0"])
        self.assertEqual([r["tag_name"] for r in to_prune], ["v9.999", "v9.998"])
        self.assertEqual(skipped, [])

    def test_explicit_pinned_tag_is_skipped_when_beyond_limit(self):
        releases = [_rel(1, "v9.999"), _rel(2, "v10.0")]
        for i in range(1, 10):
            releases.append(_rel(100 + i, f"v10.{i}"))

        pinned = {"v10.0"}
        keep, to_prune, skipped = ret.plan_release_retention(
            releases, max_versions=5, pinned_tags=pinned
        )
        keep_tags = {r["tag_name"] for r in keep}
        prune_tags = {r["tag_name"] for r in to_prune}
        skipped_tags = {r["tag_name"] for r in skipped}

        for i in range(5, 10):
            self.assertIn(f"v10.{i}", keep_tags)
        self.assertIn("v10.0", keep_tags)
        self.assertIn("v10.0", skipped_tags)
        self.assertNotIn("v10.0", prune_tags)

    def test_drafts_and_untagged_are_never_pruned(self):
        releases = [_rel(900, "untagged-abc123", draft=True), _rel(901, "v10.0.4", draft=True)]
        for i in range(1, 8):
            releases.append(_rel(i, f"v10.{i}"))

        _, to_prune, _ = ret.plan_release_retention(
            releases, max_versions=5, pinned_tags=frozenset()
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


if __name__ == "__main__":
    unittest.main()
