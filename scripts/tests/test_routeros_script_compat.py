#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Unit tests for RouterOS >= 7.21 script compatibility in setup-routeros-v7.rsc."""

import os
import re
import unittest

REPO_ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
RSC_PATH = os.path.join(REPO_ROOT, "scripts", "ros", "setup-routeros-v7.rsc")
MODULE_RSC_PATH = os.path.join(REPO_ROOT, "scripts", "modules", "ros", "bypass.rsc")


class TestRouterOSScriptCompat(unittest.TestCase):
    def test_generated_rsc_uses_dynamic_parse_for_container_compat(self):
        with open(RSC_PATH, "r", encoding="utf-8") as f:
            content = f.read()

        self.assertIn(":local rosVerCode", content)
        self.assertIn(":parse", content)
        self.assertIn("mountlists=", content)
        self.assertIn("memory-high=", content)

        # Top-level bare container add/set/mounts commands must NOT contain conflicting 7.21+/legacy keys
        # outside quoted strings passed to [:parse "..."]
        for lineno, line in enumerate(content.splitlines(), start=1):
            stripped = line.strip()
            if not stripped or stripped.startswith("#"):
                continue
            if "[:parse" in stripped or stripped.startswith(":local "):
                continue
            # Ensure no bare /container mounts add name= or mountlists= or mounts= or ram-high=
            if "/container mounts add" in stripped or "/container mounts set" in stripped or "/container add " in stripped:
                self.fail(f"Line {lineno} has bare /container command outside [:parse]: {stripped}")
            if re.search(r"(^|\s)(mounts|mountlists|ram-high|memory-high|memory-max)=", stripped):
                # Allow read-only inspection :if ([len [/container mounts find ...]] = 0) etc.
                if "find " not in stripped and ":put" not in stripped:
                    self.fail(f"Line {lineno} has bare version-specific container key outside [:parse]: {stripped}")

    def test_module_bypass_syncs_with_generated_rsc(self):
        with open(MODULE_RSC_PATH, "r", encoding="utf-8") as f:
            mod = f.read()
        with open(RSC_PATH, "r", encoding="utf-8") as f:
            gen = f.read()
        self.assertIn("rosVerCode", mod)
        self.assertIn("rosVerCode", gen)


if __name__ == "__main__":
    unittest.main()
