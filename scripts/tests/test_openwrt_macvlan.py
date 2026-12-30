"""Exercise installer fragments with shell doubles. No Docker daemon or router needed."""
import os
import runpy
import shutil
import subprocess
import unittest
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parents[1]
MODULE = (SCRIPTS / 'modules/platform_openwrt_docker.sh').read_text(encoding='utf-8')
ENTRY = (SCRIPTS / 'docker/entrypoint.sh').read_text(encoding='utf-8')


def _find_posix_sh():
    for cand in ('sh', 'bash'):
        p = shutil.which(cand)
        if p:
            return p
    for win_git in (
        r'C:\Program Files\Git\bin\sh.exe',
        r'C:\Program Files\Git\usr\bin\sh.exe',
    ):
        if os.path.exists(win_git):
            return win_git
    return None


SH = _find_posix_sh()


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
        create = fragment('SHIM_IP=""', 'if ! ip link show macvlan-shim')
        for default, expected in [('198.51.100.1 dev eth2', '192.0.2.228'),
                                  ('192.0.2.254 dev br-lan', '192.0.2.254'),
                                  ('192.0.2.228 dev br-lan', '192.0.2.228')]:
            with self.subTest(default=default):
                out = self.shell(f'ip() {{ echo "default via {default}"; }}\n' + choose + create + '\necho shim=$SHIM_IP')
                self.assertIn('--gateway=' + expected + ' ', out)
                if default.startswith('192.0.2.228 '):
                    self.assertIn('shim=192.0.2.229', out)

    def test_shim_ip_conflict_and_override(self):
        choose = fragment('SHIM_IP=""', 'MACVLAN_GW=')
        # All candidates (228..231) occupied -> must fail loudly instead of falling back to .231
        conflict_vars = 'IP_PREFIX=192.0.2\nCUBEX_IP=192.0.2.228\nROUTER_IP=192.0.2.229\nUPSTREAM_GW=192.0.2.230\n'
        # Make 231 also collide by checking the error branch via explicit CUBEX_SHIM_IP conflict
        self.shell(conflict_vars + 'CUBEX_SHIM_IP=192.0.2.228\n' + choose, success=False)
        self.shell(conflict_vars + 'CUBEX_SHIM_IP=198.51.100.5\n' + choose, success=False)
        # Valid override succeeds
        out = self.shell(conflict_vars + 'CUBEX_SHIM_IP=192.0.2.240\n' + choose + '\necho shim=$SHIM_IP')
        self.assertIn('shim=192.0.2.240', out)
        # Also verify no silent fallback remains in source
        self.assertIn('请通过 CUBEX_SHIM_IP=', choose)
        self.assertIn('if [ -z "$SHIM_IP" ]; then', choose)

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
        setup = fragment('_ow_probe_dns_sentinel()', '_DNSMASQ_BAK=')
        self.assertLess(MODULE.index('_ow_try=0'), MODULE.index('uci add_list dhcp.@dnsmasq[0].server='))
        out = self.shell(setup)
        self.assertIn('ip route replace 198.18.0.0/15 via 192.0.2.11 dev macvlan-shim', out)
        self.assertIn('network.cubex_fakeip.interface=cubex_shim', out)
        # Legacy offline image hint (non-blocking)
        self.assertIn('旧版镜像入口脚本不包含', setup)
        # Minimal BusyBox fallback: nslookup -type=A fails, plain nslookup succeeds
        bb_nslookup = 'nslookup() { if [ "$1" = "-type=A" ]; then return 1; fi; echo "Address: 127.0.20.26"; }'
        self.assertIn('network.cubex_fakeip.interface=cubex_shim', self.shell(bb_nslookup + '\n' + setup))
        for failed in ['nslookup() { echo SERVFAIL; }', 'docker() { return 1; }', 'ip() { return 1; }']:
            with self.subTest(failed=failed):
                self.assertNotIn('uci commit network', self.shell(failed + '\n' + setup, False))
        # Failure output prints cleanup guidance
        fail_res = subprocess.run(
            [SH, '-c', MOCKS + 'msg() { printf "%s\\n" "$*"; }\nnslookup() { echo SERVFAIL; }\n' + setup],
            capture_output=True, text=True, timeout=5
        )
        self.assertNotEqual(fail_res.returncode, 0)
        self.assertIn('docker rm -f cubex', fail_res.stderr)
        self.assertIn('docker network rm cubex-macvlan', fail_res.stderr)

    def test_dnsmasq_only_and_legacy_opt6_cleanup(self):
        apply_dns = fragment('uci -q delete dhcp.@dnsmasq[0].rebind_domain', 'uci set dhcp.lan.dns_service=')
        self.assertNotIn('uci add_list dhcp.lan.dhcp_option=', apply_dns)
        mock_uci = '''
uci() {
    if [ "$1" = "-q" ] && [ "$2" = "get" ] && [ "$3" = "dhcp.lan.dhcp_option" ]; then
        echo "3,192.0.2.1 6,192.0.2.1 6,192.0.2.11"
        return 0
    fi
    echo "uci $*"
}
'''
        out = self.shell(mock_uci + apply_dns)
        lines = out.splitlines()
        self.assertIn('uci -q del_list dhcp.lan.dhcp_option=6,192.0.2.11', lines)
        self.assertNotIn('uci -q del_list dhcp.lan.dhcp_option=6,192.0.2.1', lines)
        self.assertNotIn('uci -q del_list dhcp.lan.dhcp_option=3,192.0.2.1', lines)
        self.assertIn('uci add_list dhcp.@dnsmasq[0].server=192.0.2.11', lines)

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

    def test_watchdog_route_and_dnsmasq_only(self):
        wd_body = fragment('_wd_route=', '\n    sleep 2\ndone')
        self.assertNotIn('dhcp.lan.dhcp_option', wd_body)
        self.assertIn('/etc/init.d/dnsmasq restart', wd_body)
        check = fragment('_need_restore=0', '        case " $_wd_srv')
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
