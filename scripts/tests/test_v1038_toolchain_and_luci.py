"""Unit tests for v10.3.8 toolchain slimming, Dockerfile alignment, and LuCI least-privilege ACL."""
import json
import re
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / "scripts"
sys.path.insert(0, str(SCRIPTS))

import compile_linux  # noqa: E402


class ToolchainSlimmingTest(unittest.TestCase):
    def test_go_version_parsing_and_nojsonv2_gating(self):
        self.assertEqual(compile_linux.parse_go_version("go version go1.26.3 linux/amd64"), (1, 26))
        self.assertEqual(compile_linux.parse_go_version("go version go1.27.0 windows/amd64"), (1, 27))
        self.assertFalse(compile_linux.should_disable_jsonv2("go version go1.26.3 linux/amd64"))
        self.assertTrue(compile_linux.should_disable_jsonv2("go version go1.27.0 windows/amd64"))

        env26 = compile_linux.apply_go_experiments({"CGO_ENABLED": "0"}, "go version go1.26.3 linux/amd64")
        self.assertNotIn("GOEXPERIMENT", env26)

        env27 = compile_linux.apply_go_experiments({"CGO_ENABLED": "0"}, "go version go1.27.0 windows/amd64")
        self.assertEqual(env27.get("GOEXPERIMENT"), "nojsonv2")

        env27_custom = compile_linux.apply_go_experiments(
            {"CGO_ENABLED": "0", "GOEXPERIMENT": "greenteagc"},
            "go version go1.27.1 linux/arm64",
        )
        self.assertEqual(env27_custom.get("GOEXPERIMENT"), "greenteagc,nojsonv2")

    def test_dockerfile_aligns_gcflags_and_keeps_go126(self):
        df = (ROOT / "Dockerfile").read_text(encoding="utf-8")
        self.assertIn("golang:1.26-alpine", df)
        self.assertIn("-gcflags=all=-l", df)
        self.assertNotIn('-gcflags="golang.org/x/...=-l"', df)


class LuCILeastPrivilegeAndSymmetryTest(unittest.TestCase):
    def _extract_acl_json(self, script_text: str) -> dict:
        m = re.search(
            r"cat <<'EOF' > /usr/share/rpcd/acl\.d/luci-app-cubex\.json\s*\n(.*?)\nEOF",
            script_text,
            re.S,
        )
        self.assertIsNotNone(m, "rpcd ACL heredoc not found")
        return json.loads(m.group(1))

    def _assert_acl_safe(self, acl: dict, allowed_exec_paths: set):
        policy = acl["luci-app-cubex"]
        read_files = policy.get("read", {}).get("file", {})
        write_files = policy.get("write", {}).get("file", {})
        all_files = {**read_files, **write_files}
        for path, perms in all_files.items():
            self.assertNotIn(path, ("*", "/bin/sh", "/bin/ash", "/usr/bin/env"))
            self.assertNotIn("/bin/", path)
            self.assertIn(path, allowed_exec_paths, f"unexpected file ACL: {path}")
            self.assertEqual(perms, ["exec"])
        self.assertNotIn("cgi-io", policy.get("write", {}))
        self.assertNotIn("file", policy.get("write", {}))

    def test_istoreos_luci_acl_and_uninstall_symmetry(self):
        inst = (SCRIPTS / "modules/platform_istoreos_run.sh").read_text(encoding="utf-8")
        uninst = (SCRIPTS / "modules/istoreos_uninstall.sh").read_text(encoding="utf-8")

        acl = self._extract_acl_json(inst)
        self._assert_acl_safe(acl, {"/etc/init.d/cubex", "/usr/libexec/cubex-luci-direct"})

        self.assertIn("set --", inst)
        for rel_path in (
            "/usr/libexec/cubex-luci-direct",
            "/usr/share/luci/menu.d/luci-app-cubex.json",
            "/usr/share/rpcd/acl.d/luci-app-cubex.json",
            "/www/luci-static/resources/view/cubex/dashboard.js",
        ):
            self.assertIn(rel_path, inst, f"installer missing {rel_path}")
            self.assertIn(rel_path, uninst, f"uninstaller missing {rel_path}")

    def test_openwrt_docker_luci_on_demand_acl_and_uninstall_symmetry(self):
        mod = (SCRIPTS / "modules/platform_openwrt_docker.sh").read_text(encoding="utf-8")
        self.assertIn("if [ -x /etc/init.d/uhttpd ] || [ -d /www/luci-static/resources/view ]; then", mod)

        acl = self._extract_acl_json(mod)
        self._assert_acl_safe(acl, {"/etc/init.d/cubex-watchdog", "/usr/libexec/cubex-luci-direct"})

        uninst_idx = mod.index('cat <<EOF > "${OW_DATA_DIR}/uninstall.sh"')
        uninst = mod[uninst_idx:]
        for rel_path in (
            "/usr/libexec/cubex-luci-direct",
            "/usr/share/luci/menu.d/luci-app-cubex.json",
            "/usr/share/rpcd/acl.d/luci-app-cubex.json",
            "/www/luci-static/resources/view/cubex/dashboard.js",
        ):
            self.assertIn(rel_path, mod[:uninst_idx], f"installer missing {rel_path}")
            self.assertIn(rel_path, uninst, f"docker uninstall missing {rel_path}")


if __name__ == "__main__":
    unittest.main()
