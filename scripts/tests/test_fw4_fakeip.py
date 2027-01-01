"""Exercise the two fw4 setup fragments without touching a router."""
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SH = shutil.which('sh')
MOCK = '''
set -e
IS_FW4=1
_OW_IS_FW4=1
policy=$1
uci() {
    case "$*" in
        '-q get firewall.cubex_fakeip_hairpin.target')
            [ "$policy" != absent ] || return 1
            echo MASQUERADE ;;
        '-q get firewall.cubex_fakeip_hairpin.enabled')
            [ "$policy" != default ] || return 1
            echo "$policy" ;;
        *) echo "$*" ;;
    esac
}
'''


@unittest.skipUnless(SH, 'requires POSIX sh')
class FakeIPPolicyTest(unittest.TestCase):
    def test_setup_preserves_policy(self):
        for path in ('internal/openwrt/client.go', 'scripts/modules/platform_istoreos_run.sh'):
            source = (ROOT / path).read_text(encoding='utf-8')
            start = source.index('uci set firewall.cubex_bypass=rule')
            script = source[start:source.index('uci commit firewall', start)]
            for policy in ('absent', '0', '1', 'default'):
                with self.subTest(path=path, policy=policy):
                    out = subprocess.check_output([SH, '-c', MOCK + script, 'test', policy], text=True)
                    self.assertIn('set firewall.cubex_bypass.target=ACCEPT', out)
                    self.assertIn('set firewall.cubex_bypass.no_flow_offload=1', out)
                    self.assertNotIn('firewall.cubex_fakeip_hairpin', out)
                    warn = path.endswith('.go') and policy in ('1', 'default')
                    self.assertEqual('CUBEX_FAKEIP_SNAT:enabled' in out, warn)
