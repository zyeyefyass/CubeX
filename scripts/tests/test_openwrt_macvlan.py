"""Exercise installer fragments with shell doubles. No Docker daemon or router needed."""
import runpy
import shutil
import subprocess
import unittest
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parents[1]
MODULE = (SCRIPTS / 'modules/platform_openwrt_docker.sh').read_text(encoding='utf-8')
ENTRY = (SCRIPTS / 'docker/entrypoint.sh').read_text(encoding='utf-8')
SH = shutil.which('sh')


def fragment(start, end, source=MODULE):
    i = source.index(start)
    return source[i:source.index(end, i)]


MOCKS = '''
set -e
ROUTER_IP=192.0.2.1
CUBEX_IP=192.0.2.11
SHIM_IP=192.0.2.228
CONTAINER_NAME=cubex
LAN_IF=br-lan
NET_NAME=cubex-macvlan
SUBNET=192.0.2.0/24
msg() { :; }
sleep() { :; }
uci() { echo "uci $*"; }
ip() { echo "ip $*"; }
docker() { echo "docker $*"; }
nslookup() { echo 'Address: 127.0.20.26'; }
'''


@unittest.skipUnless(SH, 'requires POSIX shell')
class MacvlanInstaller(unittest.TestCase):
    def shell(self, body, success=True):
        result = subprocess.run([SH, '-c', MOCKS + body], capture_output=True,
                                text=True, timeout=5)
        self.assertEqual(result.returncode == 0, success, result)
        return result.stdout

    def test_docker_gateway(self):
        choose = fragment('IP_PREFIX=$(printf', 'NET_NAME="cubex-macvlan"')
        create = fragment('for _ow_shim in', 'if ! ip link show macvlan-shim')
        for default, expected in [('198.51.100.1 dev eth2', '192.0.2.228'),
                                  ('192.0.2.254 dev br-lan', '192.0.2.254'),
                                  ('192.0.2.228 dev br-lan', '192.0.2.228')]:
            with self.subTest(default=default):
                out = self.shell(f'ip() {{ echo "default via {default}"; }}\n' + choose + create + '\necho shim=$SHIM_IP')
                self.assertIn('--gateway=' + expected + ' ', out)
                if default.startswith('192.0.2.228 '):
                    self.assertIn('shim=192.0.2.229', out)

    def test_shared_network_stops_before_container_removal(self):
        check = fragment('if ! command -v nslookup', '    CUBEX_IP=""')
        out = self.shell('docker() { case "$*" in *rm*) echo stopped ;; *) echo other ;; esac; }\n' + check, False)
        self.assertNotIn('stopped', out)

    def test_startup_route(self):
        route = fragment('if [ "${CUBEX_HOST_PLATFORM:-}" = openwrt ]', '# 3. Enable', ENTRY)
        env = ('CUBEX_OPENWRT_ROUTER_IP=$ROUTER_IP\nCUBEX_OPENWRT_SHIM_IP=$SHIM_IP\n'
               'CUBEX_HOST_PLATFORM=openwrt\n')
        self.assertEqual(self.shell(env + 'CUBEX_NETWORK_MODE=host\n' + route), '')
        self.assertIn('ip route replace 192.0.2.1/32 via 192.0.2.228 dev eth0',
                      self.shell(env + 'CUBEX_NETWORK_MODE=macvlan\n' + route))

    def test_preflight_and_fakeip(self):
        setup = fragment('_ow_try=0', '_DNSMASQ_BAK=')
        self.assertLess(MODULE.index('_ow_try=0'), MODULE.index('uci add_list dhcp.lan.dhcp_option='))
        out = self.shell(setup)
        self.assertIn('ip route replace 198.18.0.0/15 via 192.0.2.11 dev macvlan-shim', out)
        self.assertIn('network.cubex_fakeip.interface=cubex_shim', out)
        for failed in ['nslookup() { echo SERVFAIL; }', 'docker() { return 1; }', 'ip() { return 1; }']:
            with self.subTest(failed=failed):
                self.assertNotIn('uci commit network', self.shell(failed + '\n' + setup, False))

    def test_dns_rules_and_cleanup(self):
        out = self.shell(fragment('uci -q delete firewall.cubex_dns_redir_udp', '    if [ "$(uci -q get firewall.@defaults'))
        cleanup = fragment('for _fk in cubex_bypass', '; do')
        for proto in ('tcp', 'udp'):
            redir = 'firewall.cubex_dns_redir_' + proto
            self.assertIn(redir + '.src_ip=!192.0.2.11', out)
            nat = 'cubex_dns_hairpin_' + proto
            self.assertIn(nat, cleanup.split())
            for field in ['src=lan', 'src_ip=192.0.2.0/24', 'dest_ip=192.0.2.11',
                          'dest_port=53', 'proto=' + proto, 'target=MASQUERADE']:
                self.assertIn('uci set firewall.' + nat + '.' + field + '\n', out)

    def test_watchdog_route(self):
        check = fragment('_need_restore=0', '        case " $_wd_opts')
        for dev, restore in [('br-lan', '1'), ('macvlan-shim', '0'), ('macvlan-shim2', '1')]:
            out = self.shell(f'_wd_route="198.18.0.0/15 via $CUBEX_IP dev {dev} proto static"\n'
                             + check + 'echo $_need_restore')
            self.assertEqual(out.strip(), restore)
        repair = fragment('if ! ip route replace 198.18.0.0/15', '            if command -v conntrack')
        self.assertIn('via 192.0.2.11 dev macvlan-shim', self.shell('for attempt in 1; do\n' + repair + 'done'))
        self.assertNotIn('restored', self.shell('ip() { return 1; }\nfor attempt in 1; do\n' + repair + 'echo restored; done'))


class MacvlanVerifier(unittest.TestCase):
    def test_route_device(self):
        verify = runpy.run_path(str(SCRIPTS / 'verify_big_three_routers.py'))['istore_route_ok']
        gw = '192.0.2.11'
        info = ['shim=macvlan-shim', 'target=' + gw, 'iface=cubex_shim']
        route = '198.18.0.0/15 via ' + gw + ' dev '
        self.assertFalse(verify(info + [route + 'br-lan'], gw))
        self.assertTrue(verify(info + [route + 'macvlan-shim proto static'], gw))
        self.assertTrue(verify([route + 'br-lan'], gw))
        self.assertFalse(verify([route + 'br-lan'], '192.0.2.1'))
