import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
OW_DOCKER = ROOT / "scripts" / "modules" / "platform_openwrt_docker.sh"
ISTORE_UNINST = ROOT / "scripts" / "modules" / "istoreos_uninstall.sh"
ISTORE_RUN = ROOT / "scripts" / "modules" / "platform_istoreos_run.sh"
LINUX_MOD = ROOT / "scripts" / "modules" / "platform_linux.sh"
FNOS_MOD = ROOT / "scripts" / "modules" / "platform_fnos.sh"


def find_posix_sh():
    for cand in ["sh", "bash"]:
        p = shutil.which(cand)
        if p:
            return p
    for win_git in [
        r"C:\Program Files\Git\bin\sh.exe",
        r"C:\Program Files\Git\usr\bin\sh.exe",
    ]:
        if os.path.exists(win_git):
            return win_git
    return None


class TestV1030OpenWrtDnsmasqAndCleanup(unittest.TestCase):
    def test_no_wildcard_uci_delete_for_tg_sections(self):
        for path in (OW_DOCKER, ISTORE_UNINST):
            txt = path.read_text(encoding="utf-8")
            self.assertNotRegex(
                txt,
                r"uci\s+(?:-q\s+)?delete\s+['\"]?(?:network|firewall|mwan3)\.cubex_tg_\*",
                f"{path.name} must not use wildcard uci delete for cubex_tg_*",
            )
            self.assertIn("uci -q show firewall", txt)
            self.assertIn("uci -q show network", txt)
            self.assertIn("uci -q show mwan3", txt)
            self.assertIn("15-cubex-tg-exempt.nft", txt)

    def test_cgroups_v1_and_prechecks_present(self):
        run_txt = ISTORE_RUN.read_text(encoding="utf-8")
        self.assertIn("/sys/fs/cgroup/memory/memory.limit_in_bytes", run_txt)
        self.assertIn("default route", run_txt)
        self.assertIn(":53", run_txt)
        lin_txt = LINUX_MOD.read_text(encoding="utf-8")
        self.assertIn(":53", lin_txt)
        fnos_txt = FNOS_MOD.read_text(encoding="utf-8")
        self.assertIn("_fnos_port_busy", fnos_txt)
        # Issue #28 zero-env br-lan Console URL priority
        self.assertIn("network.lan.ipaddr", run_txt)
        self.assertIn("br-lan", run_txt)
        self.assertIn("usb*|wwan*|rndis*|ecm*|ppp*", run_txt)

    def test_dnsmasq_idempotent_backup_and_multivalue_restore_with_mock_uci(self):
        sh_bin = find_posix_sh()
        if not sh_bin:
            self.skipTest("no POSIX sh available")

        ow_txt = OW_DOCKER.read_text(encoding="utf-8")
        # Extract backup+apply snippet and restore snippet directly from source module
        m_apply = re.search(
            r'(_DNSMASQ_BAK="\$\{OW_DATA_DIR\}/dnsmasq_orig\.cubex\.bak".*?/etc/init\.d/dnsmasq (?:restart|reload) >/dev/null 2>&1 \|\| /etc/init\.d/dnsmasq (?:reload|restart) >/dev/null 2>&1 \|\| true)',
            ow_txt,
            re.S,
        )
        m_restore = re.search(
            r'(_DNSMASQ_BAK="\$\{OW_DATA_DIR\}/dnsmasq_orig\.cubex\.bak"\s+if \[ -f "\$_DNSMASQ_BAK" \]; then.*?/etc/init\.d/dnsmasq reload >/dev/null 2>&1 \|\| true)',
            ow_txt,
            re.S,
        )
        self.assertIsNotNone(m_apply, "dnsmasq backup+apply snippet not found")
        self.assertIsNotNone(m_restore, "dnsmasq restore snippet not found")

        with tempfile.TemporaryDirectory() as td:
            td_p = Path(td)
            bin_dir = td_p / "bin"
            bin_dir.mkdir()
            state_file = td_p / "uci_state.txt"
            state_file.write_text(
                "\n".join(
                    [
                        "SCALAR dhcp.@dnsmasq[0].rebind_protection=1",
                        "SCALAR dhcp.@dnsmasq[0].noresolv=0",
                        "LIST dhcp.@dnsmasq[0].rebind_domain=corp.example.internal",
                        "LIST dhcp.@dnsmasq[0].rebind_domain=nas.example.internal",
                        "LIST dhcp.@dnsmasq[0].server=223.5.5.5",
                        "LIST dhcp.@dnsmasq[0].server=119.29.29.29",
                        "LIST dhcp.lan.dhcp_option=3,192.0.2.1",
                        "LIST dhcp.lan.dhcp_option=6,192.0.2.1",
                    ]
                )
                + "\n",
                encoding="utf-8",
            )
            orig_state = state_file.read_text(encoding="utf-8")

            ow_data = td_p / "ow_data"
            ow_data.mkdir()
            # Define shell function uci() to avoid Windows drive-letter colon breaking PATH
            test_sh = td_p / "run_test.sh"
            test_sh.write_text(
                f"""#!/bin/sh
set -e
STATE="{state_file.as_posix()}"
uci() {{
  if [ "$1" = "-q" ]; then shift; fi
  CMD="$1"; shift
  case "$CMD" in
    get)
      KEY="$1"
      SVAL=$(awk -v k="$KEY=" '$1=="SCALAR" && index($2,k)==1 {{print substr($2,length(k)+1)}}' "$STATE")
      if [ -n "$SVAL" ]; then echo "$SVAL"; return 0; fi
      LVAL=$(awk -v k="$KEY=" '$1=="LIST" && index($2,k)==1 {{print substr($2,length(k)+1)}}' "$STATE" | tr '\\n' ' ' | sed 's/ $//')
      if [ -n "$LVAL" ]; then echo "$LVAL"; return 0; fi
      return 1
      ;;
    set)
      KV="$1"; K="${{KV%%=*}}"; V="${{KV#*=}}"
      awk -v p="$K=" '!(($1=="SCALAR" || $1=="LIST") && index($2,p)==1)' "$STATE" > "$STATE.tmp"
      echo "SCALAR $K=$V" >> "$STATE.tmp"
      mv "$STATE.tmp" "$STATE"
      ;;
    delete)
      K="$1"
      awk -v p="$K=" '!(($1=="SCALAR" || $1=="LIST") && index($2,p)==1)' "$STATE" > "$STATE.tmp"
      mv "$STATE.tmp" "$STATE"
      ;;
    add_list)
      KV="$1"; K="${{KV%%=*}}"; V="${{KV#*=}}"
      echo "LIST $K=$V" >> "$STATE"
      ;;
    del_list)
      KV="$1"; K="${{KV%%=*}}"; V="${{KV#*=}}"
      grep -v -F "LIST $K=$V" "$STATE" > "$STATE.tmp" || true
      mv "$STATE.tmp" "$STATE"
      ;;
    commit)
      return 0
      ;;
  esac
}}
OW_DATA_DIR="{ow_data.as_posix()}"
CUBEX_IP="192.0.2.10"
# 1. First install (backs up orig and modifies dnsmasq)
{m_apply.group(1)}
cp "$OW_DATA_DIR/dnsmasq_orig.cubex.bak" "$OW_DATA_DIR/bak_after_first"
# 2. Second install / reinstall (must NOT overwrite original backup)
CUBEX_IP="192.0.2.20"
{m_apply.group(1)}
cmp -s "$OW_DATA_DIR/dnsmasq_orig.cubex.bak" "$OW_DATA_DIR/bak_after_first"
# 3. Uninstall restore (must restore exact original multi-value lists & scalars)
{m_restore.group(1)}
[ ! -f "$OW_DATA_DIR/dnsmasq_orig.cubex.bak" ]
""",
                encoding="utf-8",
            )
            proc = subprocess.run([sh_bin, test_sh.as_posix()], capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, f"stderr={proc.stderr}\nstdout={proc.stdout}")

            restored_lines = sorted(
                [ln.strip() for ln in state_file.read_text(encoding="utf-8").splitlines() if ln.strip()]
            )
            orig_lines = sorted([ln.strip() for ln in orig_state.splitlines() if ln.strip()])
            self.assertEqual(restored_lines, orig_lines)


if __name__ == "__main__":
    unittest.main()
