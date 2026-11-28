#!/bin/sh
# DEPRECATED: install_openwrt_docker.sh will be removed in the next release; forwarding to install.sh --platform=openwrt-docker.
printf '%s\n' '[DEPRECATED] install_openwrt_docker.sh 已弃用（下个版本彻底删除），正转发至 install.sh --platform=openwrt-docker...' >&2
_D=$(dirname "$0" 2>/dev/null || echo .); for _p in "$_D/install.sh" "$_D/../install.sh" "$_D/../../install.sh" ./install.sh; do [ -f "$_p" ] && exec sh "$_p" --platform=openwrt-docker "$@"; done
_T="/tmp/cubex_inst_$$.sh"; for _m in https://gh-proxy.com/ https://ghfast.top/ https://ghproxy.net/ https://gh.ddlc.top/ ""; do _u="${_m}https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh"; rm -f "$_T"; (curl -4 -fsSL --connect-timeout 5 -m 20 -o "$_T" "$_u" 2>/dev/null || wget -q -T 20 -O "$_T" "$_u" 2>/dev/null) && head -n1 "$_T" 2>/dev/null | grep -q '^#!/bin/sh' && { sh "$_T" --platform=openwrt-docker "$@"; _r=$?; rm -f "$_T"; exit "$_r"; }; done; rm -f "$_T"; echo "❌ 无法拉取 install.sh" >&2; exit 1
