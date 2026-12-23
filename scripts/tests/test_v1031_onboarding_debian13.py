import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
ISTORE_RUN = ROOT / "scripts" / "modules" / "platform_istoreos_run.sh"
LINUX_MOD = ROOT / "scripts" / "modules" / "platform_linux.sh"


class TestV1031OnboardingAndDebian13(unittest.TestCase):
    def test_istoreos_run_prints_missing_core_hint(self):
        txt = ISTORE_RUN.read_text(encoding="utf-8")
        self.assertIn("未内置双核", txt)
        self.assertIn("${INSTALL_DIR}/bin/mihomo", txt)
        self.assertIn("${INSTALL_DIR}/bin/sing-box", txt)
        self.assertIn("chmod +x", txt)

    def test_platform_linux_debian13_inextos_compat(self):
        txt = LINUX_MOD.read_text(encoding="utf-8")
        # Must not lock out Debian 13 (trixie) by hardcoded version check
        self.assertIsNone(re.search(r'VERSION_ID.*(?:11|12)\s*\]', txt))
        # Must keep :53 non-destructive preflight, TUN passthrough, and systemd-resolved guidance
        self.assertIn(":53", txt)
        self.assertIn("/dev/net/tun", txt)
        self.assertIn("systemd-resolved", txt)
        self.assertIn("99-cubex.conf", txt)
        self.assertNotIn("killall dnsmasq", txt)
        self.assertNotIn("systemctl stop systemd-resolved", txt)


if __name__ == "__main__":
    unittest.main()
