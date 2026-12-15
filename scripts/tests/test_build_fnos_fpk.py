#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Unit tests for scripts/build_fnos_fpk.py & scripts/audit_release_artifacts.py fnOS .fpk platform gating."""

import hashlib
import io
import os
import re
import sys
import tarfile
import tempfile
import unittest

SCRIPT_DIR = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if SCRIPT_DIR not in sys.path:
    sys.path.insert(0, SCRIPT_DIR)

import audit_release_artifacts as audit  # noqa: E402
import build_fnos_fpk as fpk_builder  # noqa: E402


def _make_fake_fpk(path: str, manifest_text: str) -> None:
    app_buf = io.BytesIO()
    with tarfile.open(fileobj=app_buf, mode="w:gz") as atf:
        data = b"version: '3.8'\nservices: {}\n"
        ti = tarfile.TarInfo(name="docker/docker-compose.yaml")
        ti.size = len(data)
        atf.addfile(ti, io.BytesIO(data))
    app_bytes = app_buf.getvalue()
    checksum = hashlib.md5(app_bytes).hexdigest()
    full_manifest = manifest_text.rstrip() + f"\nchecksum              = {checksum}\n"

    with tarfile.open(path, "w:gz") as tf:
        m_bytes = full_manifest.encode("utf-8")
        mi = tarfile.TarInfo(name="manifest")
        mi.size = len(m_bytes)
        tf.addfile(mi, io.BytesIO(m_bytes))

        ai = tarfile.TarInfo(name="app.tgz")
        ai.size = len(app_bytes)
        tf.addfile(ai, io.BytesIO(app_bytes))


class TestBuildFnosFpkManifest(unittest.TestCase):
    def test_resolve_fnos_platform_mapping(self):
        self.assertEqual(fpk_builder.resolve_fnos_platform("x86_64"), "x86")
        self.assertEqual(fpk_builder.resolve_fnos_platform("aarch64"), "arm")
        self.assertEqual(fpk_builder.resolve_fnos_platform("arm64"), "arm")
        self.assertEqual(fpk_builder.resolve_fnos_platform("x86_64", "x86"), "x86")
        self.assertEqual(fpk_builder.resolve_fnos_platform("aarch64", "arm"), "arm")

    def test_prepare_and_build_fpk_writes_nonempty_matching_platform(self):
        orig_cwd = os.getcwd()
        with tempfile.TemporaryDirectory() as tmpdir:
            try:
                os.chdir(tmpdir)
                for arch_name, fnos_arch, fnos_plat in (
                    ("amd64", "x86_64", "x86"),
                    ("arm64", "aarch64", "arm"),
                ):
                    pkg_dir = fpk_builder.prepare_fnos_project_tree(arch=fnos_arch, platform=fnos_plat)
                    manifest_path = os.path.join(pkg_dir, "manifest")
                    with open(manifest_path, "r", encoding="utf-8") as f:
                        m_text = f.read()
                    self.assertRegex(m_text, rf"(?m)^arch\s*=\s*{re.escape(fnos_arch)}$")
                    self.assertRegex(m_text, rf"(?m)^platform\s*=\s*{re.escape(fnos_plat)}$")

                    out_fpk = os.path.join(tmpdir, f"cubex_fnos_v{fpk_builder.VERSION}_{arch_name}.fpk")
                    fpk_builder.build_with_python_fallback(pkg_dir, out_fpk)
                    errs, _ = audit.audit_fpk(
                        out_fpk,
                        expected_version=f"v{fpk_builder.VERSION}",
                        allow_windows=False,
                    )
                    self.assertEqual(errs, [], f"unexpected audit errors for {arch_name}: {errs}")
            finally:
                os.chdir(orig_cwd)

    def test_audit_fnos_fpk_rejects_empty_or_mismatched_platform(self):
        ver = fpk_builder.VERSION
        with tempfile.TemporaryDirectory() as tmpdir:
            bad_empty = os.path.join(tmpdir, f"cubex_fnos_v{ver}_arm64.fpk")
            _make_fake_fpk(
                bad_empty,
                f"appname = cubex\nversion = {ver}\narch = aarch64\nplatform = \n",
            )
            errs_empty, _ = audit.audit_fpk(bad_empty, expected_version=f"v{ver}")
            self.assertTrue(any("EMPTY PLATFORM" in e for e in errs_empty), errs_empty)

            bad_mismatch = os.path.join(tmpdir, f"cubex_fnos_v{ver}_arm64.fpk")
            _make_fake_fpk(
                bad_mismatch,
                f"appname = cubex\nversion = {ver}\narch = aarch64\nplatform = x86\n",
            )
            errs_mismatch, _ = audit.audit_fpk(bad_mismatch, expected_version=f"v{ver}")
            self.assertTrue(any("ARCH/PLATFORM MISMATCH" in e for e in errs_mismatch), errs_mismatch)


if __name__ == "__main__":
    unittest.main()
