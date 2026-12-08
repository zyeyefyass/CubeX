# CubeX POSIX sh Common Module (Sourced/Inlined by build_installers.py)
# Zero bashisms: no [[, no arrays, no pipefail, no <<<, no read -p, no local keyword.

CYAN='\033[0;36m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
PURPLE='\033[0;35m'
BLUE='\033[0;34m'
RED='\033[0;31m'
NC='\033[0m'
BOLD='\033[1m'

CUBEX_DEFAULT_TAG="v10.2.5"
CUBEX_GH_MIRRORS="https://gh-proxy.com DIRECT https://ghfast.top https://ghproxy.net https://gh.ddlc.top"
CUBEX_FASTEST_MIRROR=""

msg() { printf '%b\n' "$*"; }

prompt_read() {
    _pr_prompt="$1"
    printf '%s' "$_pr_prompt"
    if [ -r /dev/tty ]; then
        read -r REPLY </dev/tty || REPLY=""
    elif [ -t 0 ]; then
        read -r REPLY || REPLY=""
    else
        REPLY=""
    fi
}

pkg_run_timeout() {
    _prt_secs="$1"
    shift
    if command -v timeout >/dev/null 2>&1; then
        if timeout 1 true >/dev/null 2>&1; then
            timeout "$_prt_secs" "$@" >/dev/null 2>&1 || true
        else
            timeout -t "$_prt_secs" "$@" >/dev/null 2>&1 || true
        fi
    else
        "$@" >/dev/null 2>&1 || true
    fi
}

detect_target_arch() {
    _dta_arch=$(uname -m 2>/dev/null || echo "unknown")
    case "$_dta_arch" in
        x86_64|amd64)
            TARGET_ARCH="amd64"
            ;;
        aarch64|arm64)
            TARGET_ARCH="arm64"
            ;;
        armv7l|armv7|armhf)
            TARGET_ARCH="armv7"
            ;;
        *)
            msg "${RED}❌ 不支持的 CPU 架构: $_dta_arch (仅支持 x86_64 / arm64 / armv7l)${NC}"
            exit 1
            ;;
    esac
}

ensure_linux_base_tools() {
    if ! command -v curl >/dev/null 2>&1 || ! command -v unzip >/dev/null 2>&1 || ! command -v iptables >/dev/null 2>&1; then
        msg "${YELLOW}📦 检测到缺少基础工具 (curl / unzip / iptables)，正在自动安装依赖...${NC}"
        if command -v apt-get >/dev/null 2>&1; then
            pkg_run_timeout 10 apt-get -o Acquire::http::Timeout=5 -o Acquire::https::Timeout=5 update -y
            pkg_run_timeout 20 apt-get -o Acquire::http::Timeout=5 -o Acquire::https::Timeout=5 install -y curl ca-certificates unzip iptables iproute2 procps
        elif command -v apk >/dev/null 2>&1; then
            pkg_run_timeout 10 apk update
            pkg_run_timeout 20 apk add --no-cache curl ca-certificates unzip iptables iproute2 procps
        elif command -v opkg >/dev/null 2>&1; then
            pkg_run_timeout 10 opkg update
            pkg_run_timeout 20 opkg install curl ca-certificates ca-bundle unzip iptables ip-full procps-ng-pgrep
        elif command -v dnf >/dev/null 2>&1; then
            pkg_run_timeout 20 dnf install -y curl ca-certificates unzip iptables iproute procps-ng
        elif command -v yum >/dev/null 2>&1; then
            pkg_run_timeout 20 yum install -y curl ca-certificates unzip iptables iproute procps-ng
        fi
    fi
}

cubex_pick_latest_file() {
    _cplf_list=""
    for _cplf_f in "$@"; do
        [ -n "$_cplf_f" ] && [ -f "$_cplf_f" ] || continue
        _cplf_key=$(printf '%s\n' "$_cplf_f" | awk '
        {
            s = $0
            if (match(s, /[vV]?[0-9]+\.[0-9]+(\.[0-9]+)?/)) {
                v = substr(s, RSTART, RLENGTH)
                gsub(/^[vV]/, "", v)
                n = split(v, a, ".")
                printf "%06d.%06d.%06d %s\n", (n>=1?a[1]:0), (n>=2?a[2]:0), (n>=3?a[3]:0), s
            } else {
                printf "000000.000000.000000 %s\n", s
            }
        }')
        if [ -z "$_cplf_list" ]; then
            _cplf_list="$_cplf_key"
        else
            _cplf_list="${_cplf_list}
${_cplf_key}"
        fi
    done
    [ -n "$_cplf_list" ] || return 0
    printf '%s\n' "$_cplf_list" | sort | tail -n 1 | cut -d' ' -f2-
}

_cubex_http_get() {
    _chg_url="$1"
    _chg_timeout="${2:-8}"
    if command -v curl >/dev/null 2>&1; then
        curl -4 --http1.1 -fsSL --connect-timeout 4 -m "$_chg_timeout" "$_chg_url" 2>/dev/null || return 1
        return 0
    elif command -v wget >/dev/null 2>&1; then
        wget -q -T "$_chg_timeout" -O - "$_chg_url" 2>/dev/null || return 1
        return 0
    fi
    return 1
}

zip_is_valid() {
    _ziv_zf="$1"
    [ -s "$_ziv_zf" ] || return 1
    if command -v unzip >/dev/null 2>&1; then
        unzip -t "$_ziv_zf" >/dev/null 2>&1
        return $?
    elif command -v python3 >/dev/null 2>&1; then
        python3 -c 'import sys,zipfile; z=zipfile.ZipFile(sys.argv[1]); sys.exit(1 if z.testzip() else 0)' "$_ziv_zf" >/dev/null 2>&1
        return $?
    fi
    return 1
}

gzip_is_valid() {
    _giv_gf="$1"
    [ -s "$_giv_gf" ] || return 1
    gzip -t "$_giv_gf" >/dev/null 2>&1
    return $?
}

elf_is_valid() {
    _eiv_bf="$1"
    [ -s "$_eiv_bf" ] || return 1
    head -c 4 "$_eiv_bf" 2>/dev/null | grep -q "ELF"
    return $?
}

zip_extract_pkg() {
    _zep_zf="$1"
    _zep_dst="$2"
    _zep_preserve="$3"
    if command -v unzip >/dev/null 2>&1; then
        if [ "$_zep_preserve" = "1" ]; then
            unzip -q -o "$_zep_zf" -x "data/*" "etc/config.*" -d "$_zep_dst" 2>/dev/null || true
        else
            unzip -q -o "$_zep_zf" -d "$_zep_dst" 2>/dev/null || true
        fi
    elif command -v python3 >/dev/null 2>&1; then
        python3 -c '
import sys, os, zipfile, fnmatch
zf, dst, preserve = sys.argv[1], sys.argv[2], sys.argv[3] == "1"
with zipfile.ZipFile(zf, "r") as z:
    for m in z.infolist():
        name = m.filename.replace("\\", "/").strip("/")
        if not name: continue
        if preserve and (fnmatch.fnmatch(name, "data/*") or fnmatch.fnmatch(name, "etc/config.*")): continue
        t = os.path.join(dst, name)
        if m.is_dir() or name.endswith("/"): os.makedirs(t, exist_ok=True)
        else:
            os.makedirs(os.path.dirname(t), exist_ok=True)
            with z.open(m) as s, open(t, "wb") as d: d.write(s.read())
            if m.external_attr > 0: os.chmod(t, (m.external_attr >> 16) & 0o777)
' "$_zep_zf" "$_zep_dst" "$_zep_preserve" 2>/dev/null || true
    fi
}

cubex_probe_fastest_mirror() {
    if [ -n "$CUBEX_FASTEST_MIRROR" ]; then
        return 0
    fi
    for _pfm_m in $CUBEX_GH_MIRRORS; do
        if [ "$_pfm_m" = "DIRECT" ]; then
            _pfm_probe="https://raw.githubusercontent.com/zyeyefyass/CubeX/main/meta.json"
        else
            _pfm_probe="${_pfm_m}/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/meta.json"
        fi
        if command -v curl >/dev/null 2>&1; then
            if curl -4 --http1.1 -fsSL --connect-timeout 3 -m 4 "$_pfm_probe" >/dev/null 2>&1; then
                CUBEX_FASTEST_MIRROR="$_pfm_m"
                return 0
            fi
        elif command -v wget >/dev/null 2>&1; then
            if wget -q -T 4 -O /dev/null "$_pfm_probe" >/dev/null 2>&1; then
                CUBEX_FASTEST_MIRROR="$_pfm_m"
                return 0
            fi
        fi
    done
    return 0
}

cubex_ordered_mirrors() {
    if [ -n "$CUBEX_FASTEST_MIRROR" ]; then
        _com_list="$CUBEX_FASTEST_MIRROR"
        for _com_m in $CUBEX_GH_MIRRORS; do
            if [ "$_com_m" != "$CUBEX_FASTEST_MIRROR" ]; then
                _com_list="${_com_list} ${_com_m}"
            fi
        done
        printf '%s\n' "$_com_list"
    else
        printf '%s\n' "$CUBEX_GH_MIRRORS"
    fi
}

cubex_resolve_latest_tag() {
    _rlt_custom="$1"
    if [ -n "$_rlt_custom" ]; then
        REL_TAG="$_rlt_custom"
        return 0
    fi
    REL_TAG=""
    cubex_probe_fastest_mirror
    for _rlt_m in $(cubex_ordered_mirrors); do
        _rlt_prefix=""
        if [ "$_rlt_m" != "DIRECT" ]; then
            _rlt_prefix="${_rlt_m}/"
        fi

        # 1. Preferred: raw meta.json via domestic mirrors (works with curl or BusyBox wget, avoids api.github.com blocking)
        _rlt_meta=$(_cubex_http_get "${_rlt_prefix}https://raw.githubusercontent.com/zyeyefyass/CubeX/main/meta.json" 6 || true)
        if [ -n "$_rlt_meta" ]; then
            _rlt_cand=$(printf '%s\n' "$_rlt_meta" | grep -o '"version": *"[^"]*"' | head -n1 | cut -d'"' -f4 | grep -E '^v?[0-9]+' || true)
            if [ -n "$_rlt_cand" ]; then
                case "$_rlt_cand" in
                    v*) REL_TAG="$_rlt_cand" ;;
                    *) REL_TAG="v${_rlt_cand}" ;;
                esac
                return 0
            fi
        fi

        # 2. Fallback: GitHub API releases/latest (curl or wget)
        _rlt_json=$(_cubex_http_get "${_rlt_prefix}https://api.github.com/repos/zyeyefyass/CubeX/releases/latest" 8 || true)
        if [ -n "$_rlt_json" ]; then
            _rlt_cand=$(printf '%s\n' "$_rlt_json" | grep -o '"tag_name": *"[^"]*"' | head -n1 | cut -d'"' -f4 | grep -E '^v[0-9]+' || true)
            if [ -n "$_rlt_cand" ]; then
                REL_TAG="$_rlt_cand"
                return 0
            fi
        fi

        # 3. Fallback: GitHub releases/latest redirect Location header (curl)
        if command -v curl >/dev/null 2>&1; then
            _rlt_cand=$(curl -4 --http1.1 -sSL --connect-timeout 3 -m 5 -I "${_rlt_prefix}https://github.com/zyeyefyass/CubeX/releases/latest" 2>/dev/null | grep -i "^location:" | grep -oE 'tag/v[0-9][^/ \r\n]*' | cut -d/ -f2 | tr -d '\r\n' | grep -E '^v[0-9]+' || true)
            if [ -n "$_rlt_cand" ]; then
                REL_TAG="$_rlt_cand"
                return 0
            fi
        fi
    done
    [ -z "$REL_TAG" ] && REL_TAG="$CUBEX_DEFAULT_TAG"
}

cubex_sha256_file() {
    _csf_f="$1"
    [ -f "$_csf_f" ] || return 1
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$_csf_f" 2>/dev/null | awk '{print $1}' | tr 'A-F' 'a-f'
        return 0
    elif command -v openssl >/dev/null 2>&1; then
        openssl dgst -sha256 "$_csf_f" 2>/dev/null | awk '{print $NF}' | tr 'A-F' 'a-f'
        return 0
    elif command -v python3 >/dev/null 2>&1; then
        python3 -c 'import hashlib,sys;print(hashlib.sha256(open(sys.argv[1],"rb").read()).hexdigest().lower())' "$_csf_f" 2>/dev/null
        return 0
    fi
    return 1
}

cubex_verify_sha256() {
    _cvs_file="$1"
    _cvs_expected=$(printf '%s' "$2" | tr 'A-F' 'a-f' | tr -d ' \r\n')
    [ -n "$_cvs_expected" ] || return 0
    _cvs_actual=$(cubex_sha256_file "$_cvs_file" || true)
    [ -n "$_cvs_actual" ] || return 0
    [ "$_cvs_actual" = "$_cvs_expected" ]
}

cubex_fetch_expected_sha256() {
    _cfes_tag="$1"
    _cfes_name="$2"
    [ -n "$_cfes_tag" ] && [ -n "$_cfes_name" ] || return 0
    _cfes_url="https://github.com/zyeyefyass/CubeX/releases/download/${_cfes_tag}/SHA256SUMS"
    for _cfes_m in $(cubex_ordered_mirrors); do
        if [ "$_cfes_m" != "DIRECT" ]; then
            _cfes_link="${_cfes_m}/${_cfes_url}"
        else
            _cfes_link="${_cfes_url}"
        fi
        _cfes_body=$(_cubex_http_get "$_cfes_link" 6 || true)
        if [ -n "$_cfes_body" ]; then
            _cfes_hash=$(printf '%s\n' "$_cfes_body" | awk -v fn="$_cfes_name" '$2 == fn || $2 == ("*" fn) { print $1; exit }' | tr 'A-F' 'a-f')
            if [ -n "$_cfes_hash" ]; then
                printf '%s\n' "$_cfes_hash"
                return 0
            fi
        fi
    done
    return 0
}

cubex_is_html_error_page() {
    _cih_file="$1"
    [ -s "$_cih_file" ] || return 0
    if head -c 512 "$_cih_file" 2>/dev/null | grep -qiE '<!doctype html|<html'; then
        return 0
    fi
    return 1
}

cubex_has_cmd() {
    command -v "$1" >/dev/null 2>&1 && return 0
    [ -x "/usr/sbin/$1" ] || [ -x "/sbin/$1" ] || [ -x "/usr/local/sbin/$1" ] || [ -x "/usr/bin/$1" ] || [ -x "/bin/$1" ]
}

cubex_preflight_check_deps() {
    _cpcd_missing=""
    if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
        _cpcd_missing="${_cpcd_missing} curl/wget"
    fi
    if ! command -v tar >/dev/null 2>&1; then
        _cpcd_missing="${_cpcd_missing} tar"
    fi
    if ! cubex_has_cmd ip; then
        _cpcd_missing="${_cpcd_missing} iproute2(ip)"
    fi
    if ! cubex_has_cmd nft && ! cubex_has_cmd iptables; then
        _cpcd_missing="${_cpcd_missing} nftables/iptables"
    fi
    if [ ! -f /etc/ssl/certs/ca-certificates.crt ] && [ ! -f /etc/ssl/cert.pem ] && [ ! -f /etc/pki/tls/certs/ca-bundle.crt ]; then
        _cpcd_missing="${_cpcd_missing} ca-certificates"
    fi
    if [ -n "$_cpcd_missing" ]; then
        msg "${YELLOW}⚠️ [依赖预检] 检测到宿主机缺少组件:${_cpcd_missing}${NC}"
        msg "${YELLOW}   👉 建议安装: Debian/Ubuntu: apt-get install -y curl tar ca-certificates iproute2 nftables | Alpine: apk add curl tar ca-certificates iproute2 nftables | OpenWrt: opkg install curl tar ca-bundle ip-full nftables${NC}"
    fi
    return 0
}

cubex_download_with_mirrors() {
    _dwm_raw_url="$1"
    _dwm_dest="$2"
    _dwm_validator="$3"
    _dwm_max_time="${4:-1200}"
    _dwm_show_prog="${5:-0}"
    _dwm_expected_sha="${6:-}"
    _dwm_tmp="${_dwm_dest}.dl.$$"

    if [ -z "$_dwm_expected_sha" ] && [ -n "${REL_TAG:-}" ]; then
        _dwm_fname=$(basename "$_dwm_raw_url")
        _dwm_expected_sha=$(cubex_fetch_expected_sha256 "$REL_TAG" "$_dwm_fname" || true)
    fi

    cubex_probe_fastest_mirror
    for _dwm_m in $(cubex_ordered_mirrors); do
        if [ "$_dwm_m" != "DIRECT" ]; then
            _dwm_link="${_dwm_m}/${_dwm_raw_url}"
            msg "${CYAN}      [镜像尝试] 正在连接: ${_dwm_m}...${NC}"
        else
            _dwm_link="${_dwm_raw_url}"
            msg "${CYAN}      [官方直连] 正在连接: GitHub...${NC}"
        fi
        rm -f "$_dwm_tmp" "${_dwm_dest}.dl."* 2>/dev/null || true
        if command -v curl >/dev/null 2>&1; then
            if [ "$_dwm_show_prog" = "1" ]; then
                curl -4 --http1.1 -f -# -L --connect-timeout 8 --speed-limit 5120 --speed-time 20 --retry 1 --retry-delay 2 --retry-max-time 45 -m "$_dwm_max_time" -o "$_dwm_tmp" "$_dwm_link" 2>&1 || true
            else
                curl -4 --http1.1 -fsSL --connect-timeout 8 --speed-limit 5120 --speed-time 20 --retry 1 --retry-delay 2 --retry-max-time 45 -m "$_dwm_max_time" -o "$_dwm_tmp" "$_dwm_link" 2>/dev/null || true
            fi
        elif command -v wget >/dev/null 2>&1; then
            wget -q -T 30 -O "$_dwm_tmp" "$_dwm_link" 2>/dev/null || true
        fi

        if cubex_is_html_error_page "$_dwm_tmp"; then
            rm -f "$_dwm_tmp" 2>/dev/null || true
            continue
        fi

        _dwm_valid=0
        if [ -n "$_dwm_validator" ]; then
            if "$_dwm_validator" "$_dwm_tmp"; then
                _dwm_valid=1
            fi
        elif [ -s "$_dwm_tmp" ]; then
            _dwm_valid=1
        fi

        if [ "$_dwm_valid" -eq 1 ] && [ -n "$_dwm_expected_sha" ]; then
            if ! cubex_verify_sha256 "$_dwm_tmp" "$_dwm_expected_sha"; then
                msg "${YELLOW}      ⚠️ SHA256 校验未通过，丢弃异常下载并切换下一镜像...${NC}"
                _dwm_valid=0
            fi
        fi

        if [ "$_dwm_valid" -eq 1 ]; then
            mv -f "$_dwm_tmp" "$_dwm_dest"
            msg "${GREEN}      ✓ 下载成功并通过完整性校验！${NC}"
            return 0
        fi
        rm -f "$_dwm_tmp" 2>/dev/null || true
    done
    return 1
}

cubex_resolve_fnos_dir() {
    if [ -d "/vol1/1000/docker/cubex" ]; then
        printf '%s\n' "/vol1/1000/docker/cubex"
    elif [ -d "/vol1/1000/cubex" ]; then
        printf '%s\n' "/vol1/1000/cubex"
    elif [ -d "/vol1/1000" ]; then
        printf '%s\n' "/vol1/1000/docker/cubex"
    elif [ -d "/vol1" ]; then
        printf '%s\n' "/vol1/docker/cubex"
    elif [ -d "/vol2" ]; then
        printf '%s\n' "/vol2/docker/cubex"
    else
        printf '%s\n' "/var/lib/cubex"
    fi
}

cubex_copy_missing_tree() {
    _ccmt_src="$1"
    _ccmt_dst="$2"
    [ -d "$_ccmt_src" ] || return 0
    mkdir -p "$_ccmt_dst" 2>/dev/null || return 0
    (cd "$_ccmt_src" && find . -type d 2>/dev/null) | while IFS= read -r _ccmt_d; do
        [ "$_ccmt_d" = "." ] && continue
        mkdir -p "${_ccmt_dst}/${_ccmt_d#./}" 2>/dev/null || true
    done
    (cd "$_ccmt_src" && find . \( -type f -o -type l \) 2>/dev/null) | while IFS= read -r _ccmt_f; do
        _ccmt_rel="${_ccmt_f#./}"
        [ -n "$_ccmt_rel" ] || continue
        if [ ! -e "${_ccmt_dst}/${_ccmt_rel}" ]; then
            mkdir -p "$(dirname "${_ccmt_dst}/${_ccmt_rel}")" 2>/dev/null || true
            cp -p "${_ccmt_src}/${_ccmt_rel}" "${_ccmt_dst}/${_ccmt_rel}" 2>/dev/null || cp "${_ccmt_src}/${_ccmt_rel}" "${_ccmt_dst}/${_ccmt_rel}" 2>/dev/null || true
        fi
    done
}

# Create timestamped rollback snapshot before migrating legacy data/etc into v10 single store
cubex_backup_before_v10_migration() {
    _cbm_work="$1"
    _cbm_store="$2"
    [ -n "$_cbm_work" ] && [ -n "$_cbm_store" ] || return 0
    _cbm_ts=$(date -u +"%Y%m%d-%H%M%S" 2>/dev/null || echo "backup")
    _cbm_snap="${_cbm_store}/migrations/pre-v10-${_cbm_ts}"
    _cbm_has_legacy=0
    [ -d "${_cbm_work}/data" ] && [ ! -L "${_cbm_work}/data" ] && _cbm_has_legacy=1
    [ -d "${_cbm_work}/etc" ] && [ ! -L "${_cbm_work}/etc" ] && _cbm_has_legacy=1
    if [ "$_cbm_has_legacy" -eq 0 ]; then
        return 0
    fi

    if [ -f "${_cbm_work}/data/config.ir.json" ] && [ -f "${_cbm_store}/data/config.ir.json" ]; then
        msg "${YELLOW}⚠️ 检测到双路径冲突风险: ${_cbm_work}/data 与 ${_cbm_store}/data 均存在 config.ir.json，将优先保留单卷 store 并生成回滚快照。${NC}"
    fi

    mkdir -p "$_cbm_snap" 2>/dev/null || return 1
    if [ -d "${_cbm_work}/data" ] && [ ! -L "${_cbm_work}/data" ]; then
        cubex_copy_missing_tree "${_cbm_work}/data" "${_cbm_snap}/data"
    fi
    if [ -d "${_cbm_work}/etc" ] && [ ! -L "${_cbm_work}/etc" ]; then
        cubex_copy_missing_tree "${_cbm_work}/etc" "${_cbm_snap}/etc"
    fi
    if [ -f "${_cbm_work}/install.manifest.json" ] && [ ! -L "${_cbm_work}/install.manifest.json" ]; then
        cp -p "${_cbm_work}/install.manifest.json" "${_cbm_snap}/install.manifest.json" 2>/dev/null || cp "${_cbm_work}/install.manifest.json" "${_cbm_snap}/install.manifest.json" 2>/dev/null || true
    fi
    if [ -f "${_cbm_work}/bin/cubexd" ]; then
        mkdir -p "${_cbm_snap}/bin" 2>/dev/null || true
        cp -p "${_cbm_work}/bin/cubexd" "${_cbm_snap}/bin/cubexd" 2>/dev/null || true
    fi
    if [ ! -f "${_cbm_store}/install.manifest.json" ]; then
        printf '%s\n' "legacy_dual" > "${_cbm_snap}/.pre_v10_mode" 2>/dev/null || true
    fi
    CUBEX_LAST_MIGRATION_SNAP="$_cbm_snap"
    return 0
}

cubex_rollback_v10_migration() {
    _crm_snap="$1"
    _crm_work="$2"
    [ -n "$_crm_snap" ] && [ -d "$_crm_snap" ] && [ -n "$_crm_work" ] || return 1
    if [ -d "${_crm_snap}/data" ]; then
        [ -L "${_crm_work}/data" ] && rm -f "${_crm_work}/data" 2>/dev/null || true
        mkdir -p "${_crm_work}/data" 2>/dev/null || true
        cp -rf "${_crm_snap}/data/." "${_crm_work}/data/" 2>/dev/null || true
    fi
    if [ -d "${_crm_snap}/etc" ]; then
        [ -L "${_crm_work}/etc" ] && rm -f "${_crm_work}/etc" 2>/dev/null || true
        mkdir -p "${_crm_work}/etc" 2>/dev/null || true
        cp -rf "${_crm_snap}/etc/." "${_crm_work}/etc/" 2>/dev/null || true
    fi
    if [ -f "${_crm_snap}/install.manifest.json" ]; then
        [ -L "${_crm_work}/install.manifest.json" ] && rm -f "${_crm_work}/install.manifest.json" 2>/dev/null || true
        cp -f "${_crm_snap}/install.manifest.json" "${_crm_work}/install.manifest.json" 2>/dev/null || true
    fi
    if [ -f "${_crm_snap}/bin/cubexd" ]; then
        mkdir -p "${_crm_work}/bin" 2>/dev/null || true
        cp -f "${_crm_snap}/bin/cubexd" "${_crm_work}/bin/cubexd" 2>/dev/null || true
        chmod 755 "${_crm_work}/bin/cubexd" 2>/dev/null || true
    fi
    if [ -f "${_crm_snap}/.pre_v10_mode" ]; then
        rm -f "${_crm_work}/store/install.manifest.json" 2>/dev/null || true
        rm -rf "${_crm_work}/store/data" "${_crm_work}/store/etc" 2>/dev/null || true
    fi
    return 0
}

cubex_converge_single_store_links() {
    _ccsl_work="$1"
    _ccsl_store="$2"
    [ -n "$_ccsl_work" ] && [ -n "$_ccsl_store" ] || return 1
    mkdir -p "${_ccsl_store}/data" "${_ccsl_store}/etc/rules" 2>/dev/null || true

    if [ -d "${_ccsl_work}/data" ] && [ ! -L "${_ccsl_work}/data" ]; then
        cubex_copy_missing_tree "${_ccsl_work}/data" "${_ccsl_store}/data"
        if [ -d "${_ccsl_store}/data" ]; then
            rm -rf "${_ccsl_work}/data" 2>/dev/null || true
        fi
    fi
    if [ ! -e "${_ccsl_work}/data" ] && [ ! -L "${_ccsl_work}/data" ]; then
        ln -s "store/data" "${_ccsl_work}/data" 2>/dev/null || ln -s "${_ccsl_store}/data" "${_ccsl_work}/data" 2>/dev/null || true
    fi

    if [ -d "${_ccsl_work}/etc" ] && [ ! -L "${_ccsl_work}/etc" ]; then
        cubex_copy_missing_tree "${_ccsl_work}/etc" "${_ccsl_store}/etc"
        if [ -d "${_ccsl_store}/etc" ]; then
            rm -rf "${_ccsl_work}/etc" 2>/dev/null || true
        fi
    fi
    if [ ! -e "${_ccsl_work}/etc" ] && [ ! -L "${_ccsl_work}/etc" ]; then
        ln -s "store/etc" "${_ccsl_work}/etc" 2>/dev/null || ln -s "${_ccsl_store}/etc" "${_ccsl_work}/etc" 2>/dev/null || true
    fi
    return 0
}

cubex_cleanup_legacy_service_units() {
    if command -v systemctl >/dev/null 2>&1 && [ -d /etc/systemd/system ]; then
        if [ -f /etc/systemd/system/cubexd.service ]; then
            systemctl stop cubexd >/dev/null 2>&1 || true
            systemctl disable cubexd >/dev/null 2>&1 || true
            rm -f /etc/systemd/system/cubexd.service 2>/dev/null || true
            systemctl daemon-reload >/dev/null 2>&1 || true
        fi
    fi
    if command -v rc-service >/dev/null 2>&1 || [ -f /etc/init.d/cubexd ]; then
        if [ -f /etc/init.d/cubexd ]; then
            rc-service cubexd stop >/dev/null 2>&1 || true
            command -v rc-update >/dev/null 2>&1 && rc-update del cubexd default >/dev/null 2>&1 || true
            rm -f /etc/init.d/cubexd 2>/dev/null || true
        fi
    fi
    return 0
}

cubex_extract_native_into_store() {
    _ceni_zf="$1"
    _ceni_idir="$2"
    _ceni_store="$3"
    [ -f "$_ceni_zf" ] && [ -n "$_ceni_idir" ] && [ -n "$_ceni_store" ] || return 1
    _ceni_stage="/tmp/cubex_stage_$$"
    rm -rf "$_ceni_stage" 2>/dev/null || true
    mkdir -p "$_ceni_stage" "$_ceni_idir/bin" "${_ceni_store}/data" "${_ceni_store}/etc/rules" || return 1
    zip_extract_pkg "$_ceni_zf" "$_ceni_stage" "0"
    _ceni_root="$_ceni_stage"
    if [ ! -d "${_ceni_root}/bin" ]; then
        for _ceni_sub in "$_ceni_stage"/*; do
            if [ -d "${_ceni_sub}/bin" ]; then
                _ceni_root="$_ceni_sub"
                break
            fi
        done
    fi
    if [ -d "${_ceni_root}/bin" ]; then
        for _ceni_bf in "${_ceni_root}/bin/"*; do
            [ -f "$_ceni_bf" ] || continue
            _ceni_bn=$(basename "$_ceni_bf")
            rm -f "${_ceni_idir}/bin/${_ceni_bn}" 2>/dev/null || true
            cp -f "$_ceni_bf" "${_ceni_idir}/bin/${_ceni_bn}" 2>/dev/null || true
        done
        chmod +x "${_ceni_idir}/bin/"* 2>/dev/null || true
    fi
    for _ceni_meta in meta.json README.md LICENSE docker-compose.yml; do
        [ -f "${_ceni_root}/${_ceni_meta}" ] && cp -f "${_ceni_root}/${_ceni_meta}" "${_ceni_idir}/${_ceni_meta}" 2>/dev/null || true
    done
    if [ -d "${_ceni_root}/etc/rules" ]; then
        cp -rf "${_ceni_root}/etc/rules/." "${_ceni_store}/etc/rules/" 2>/dev/null || true
    fi
    for _ceni_gf in GeoIP.dat geosite.dat; do
        [ -f "${_ceni_root}/etc/${_ceni_gf}" ] && cp -f "${_ceni_root}/etc/${_ceni_gf}" "${_ceni_store}/etc/${_ceni_gf}" 2>/dev/null || true
    done
    for _ceni_cfg in config.yaml config.json; do
        if [ -f "${_ceni_root}/etc/${_ceni_cfg}" ] && [ ! -e "${_ceni_store}/etc/${_ceni_cfg}" ]; then
            cp -f "${_ceni_root}/etc/${_ceni_cfg}" "${_ceni_store}/etc/${_ceni_cfg}" 2>/dev/null || true
        fi
    done
    if [ -f "${_ceni_root}/data/config.ir.json" ] && [ ! -s "${_ceni_store}/data/config.ir.json" ]; then
        cp -f "${_ceni_root}/data/config.ir.json" "${_ceni_store}/data/config.ir.json" 2>/dev/null || true
    fi
    rm -rf "$_ceni_stage" 2>/dev/null || true
    return 0
}

cubex_json_escape() {
    printf '%s\n' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr -d '\r\n'
}

cubex_manifest_get() {
    _cmg_file="$1"
    _cmg_key="$2"
    [ -f "$_cmg_file" ] || return 0
    sed -n "s/.*\"${_cmg_key}\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p; s/.*\"${_cmg_key}\"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p" "$_cmg_file" 2>/dev/null | head -n 1
}

# Atomically write InstallManifest v10.0 JSON (strictly aligned with internal/config/store_layout.go)
# Args: manifest_path version platform_id deploy_method install_dir storage_mode store_dir data_dir etc_dir listen_port [network_mode]
cubex_write_install_manifest() {
    _cwim_path="$1"
    _cwim_ver="${2:-${REL_TAG:-${CUBEX_DEFAULT_TAG}}}"
    _cwim_plat="${3:-linux}"
    _cwim_method="${4:-native}"
    _cwim_idir="${5:-/opt/cubex}"
    _cwim_smode="${6:-single_store}"
    _cwim_sdir="${7:-}"
    _cwim_ddir="${8:-${_cwim_idir}/data}"
    _cwim_edir="${9:-${_cwim_idir}/etc}"
    _cwim_port="${10:-2026}"
    _cwim_net="${11:-host}"

    [ -n "$_cwim_path" ] || return 1
    case "$_cwim_port" in
        ''|*[!0-9]*) _cwim_port=2026 ;;
    esac
    if [ "$_cwim_port" -le 0 ] || [ "$_cwim_port" -gt 65535 ]; then
        _cwim_port=2026
    fi

    _cwim_parent=$(dirname "$_cwim_path")
    mkdir -p "$_cwim_parent" 2>/dev/null || return 1

    _cwim_now=$(date -u +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || echo "unknown")
    _cwim_installed_at=""
    if [ -f "$_cwim_path" ]; then
        _cwim_installed_at=$(cubex_manifest_get "$_cwim_path" "installed_at")
    fi
    [ -n "$_cwim_installed_at" ] || _cwim_installed_at="$_cwim_now"

    _cwim_ver_e=$(cubex_json_escape "$_cwim_ver")
    _cwim_plat_e=$(cubex_json_escape "$_cwim_plat")
    _cwim_method_e=$(cubex_json_escape "$_cwim_method")
    _cwim_idir_e=$(cubex_json_escape "$_cwim_idir")
    _cwim_smode_e=$(cubex_json_escape "$_cwim_smode")
    _cwim_sdir_e=$(cubex_json_escape "$_cwim_sdir")
    _cwim_ddir_e=$(cubex_json_escape "$_cwim_ddir")
    _cwim_edir_e=$(cubex_json_escape "$_cwim_edir")
    _cwim_net_e=$(cubex_json_escape "$_cwim_net")
    _cwim_inst_e=$(cubex_json_escape "$_cwim_installed_at")
    _cwim_upd_e=$(cubex_json_escape "$_cwim_now")

    _cwim_tmp="${_cwim_path}.tmp.$$"
    {
        printf '{\n'
        printf '  "schema_version": "10.0",\n'
        printf '  "version": "%s",\n' "$_cwim_ver_e"
        printf '  "platform_id": "%s",\n' "$_cwim_plat_e"
        printf '  "deploy_method": "%s",\n' "$_cwim_method_e"
        printf '  "install_dir": "%s",\n' "$_cwim_idir_e"
        printf '  "storage_mode": "%s",\n' "$_cwim_smode_e"
        if [ -n "$_cwim_sdir_e" ]; then
            printf '  "store_dir": "%s",\n' "$_cwim_sdir_e"
        fi
        printf '  "data_dir": "%s",\n' "$_cwim_ddir_e"
        printf '  "etc_dir": "%s",\n' "$_cwim_edir_e"
        printf '  "listen_port": %s,\n' "$_cwim_port"
        if [ -n "$_cwim_net_e" ]; then
            printf '  "network_mode": "%s",\n' "$_cwim_net_e"
        fi
        printf '  "installed_at": "%s",\n' "$_cwim_inst_e"
        printf '  "updated_at": "%s"\n' "$_cwim_upd_e"
        printf '}\n'
    } > "$_cwim_tmp" || {
        rm -f "$_cwim_tmp" 2>/dev/null || true
        return 1
    }
    chmod 644 "$_cwim_tmp" 2>/dev/null || true
    mv -f "$_cwim_tmp" "$_cwim_path"
}

_cubex_extract_loaded_image_ref() {
    _cel_out="$1"
    printf '%s\n' "$_cel_out" | awk '
        /^Loaded image:[[:space:]]*/ { sub(/^Loaded image:[[:space:]]*/, ""); gsub(/^[[:space:]]+|[[:space:]]+$/, ""); print; exit }
        /^Loaded image ID:[[:space:]]*/ { sub(/^Loaded image ID:[[:space:]]*/, ""); gsub(/^[[:space:]]+|[[:space:]]+$/, ""); print; exit }
    '
}

cubex_pull_or_load_docker_image() {
    _cpdi_arch="$1"
    _cpdi_pkg="${2:-}"
    _cpdi_ver="${3:-}"
    _cpdi_offline="${4:-0}"
    _cpdi_target="${5:-}"
    _cpdi_loaded=0

    # 锁定精确版本标签（防国内镜像加速站缓存陈旧 :latest 导致旧版抢占宿主机 :80）
    _cpdi_tag_ver="${_cpdi_ver:-${REL_TAG:-}}"
    if [ -z "$_cpdi_tag_ver" ] && [ "$_cpdi_offline" -ne 1 ]; then
        cubex_resolve_latest_tag ""
        _cpdi_tag_ver="${REL_TAG:-${CUBEX_DEFAULT_TAG}}"
    fi
    [ -z "$_cpdi_tag_ver" ] && _cpdi_tag_ver="${CUBEX_DEFAULT_TAG}"
    case "$_cpdi_tag_ver" in
        [0-9]*) _cpdi_tag_ver="v${_cpdi_tag_ver}" ;;
    esac
    _cpdi_exact_target="fyasshole/cubex:${_cpdi_tag_ver}"
    if [ -z "$_cpdi_target" ] || [ "$_cpdi_target" = "fyasshole/cubex:latest" ]; then
        _cpdi_target="$_cpdi_exact_target"
    fi

    # 1. Explicit --pkg tarball or local offline docker archive
    _cpdi_tar=""
    if [ -n "$_cpdi_pkg" ]; then
        if [ ! -f "$_cpdi_pkg" ] || [ ! -r "$_cpdi_pkg" ] || ! gzip_is_valid "$_cpdi_pkg"; then
            msg "${RED}❌ 指定的离线镜像包不存在、不可读或 gzip 校验失败: ${_cpdi_pkg}${NC}" >&2
            return 1
        fi
        _cpdi_tar="$_cpdi_pkg"
    else
        _cpdi_sd="${CURRENT_SCRIPT_DIR:-.}"
        _cpdi_tar=$(cubex_pick_latest_file \
            ./CubeX-*-docker-"${_cpdi_arch}".tar.gz \
            "${_cpdi_sd}/CubeX-"*"-docker-${_cpdi_arch}.tar.gz" \
            "${_cpdi_sd}/../dist/release/CubeX-"*"-docker-${_cpdi_arch}.tar.gz" \
            /tmp/CubeX-*-docker-"${_cpdi_arch}".tar.gz \
            /root/CubeX-*-docker-"${_cpdi_arch}".tar.gz)
    fi

    if [ -n "$_cpdi_tar" ] && [ -f "$_cpdi_tar" ] && gzip_is_valid "$_cpdi_tar"; then
        msg "${GREEN}📦 [离线镜像] 发现本地 Docker 归档 (${_cpdi_tar})，正在校验并载入...${NC}"
        _cpdi_load_out=$(docker load -i "$_cpdi_tar" 2>&1) && _cpdi_load_rc=0 || _cpdi_load_rc=$?
        if [ "$_cpdi_load_rc" -eq 0 ]; then
            _cpdi_tag=$(_cubex_extract_loaded_image_ref "$_cpdi_load_out" || true)
            if [ -z "$_cpdi_tag" ]; then
                _cpdi_tag=$(docker images --format '{{.Repository}}:{{.Tag}}' | grep -E "^(cubex|fyasshole/cubex|ghcr\.io/zyeyefyass/cubex):(${_cpdi_tag_ver}|latest)$" | head -n 1 || true)
            fi
            if [ -n "$_cpdi_tag" ]; then
                docker tag "$_cpdi_tag" "$_cpdi_exact_target" 2>/dev/null || true
                docker tag "$_cpdi_tag" "fyasshole/cubex:latest" 2>/dev/null || true
                docker tag "$_cpdi_tag" "cubex:latest" 2>/dev/null || true
                docker tag "$_cpdi_tag" "$_cpdi_target" 2>/dev/null || true
            fi
            docker image inspect "$_cpdi_target" >/dev/null 2>&1 && _cpdi_loaded=1
        fi
    fi

    # 2. Domestic Docker Registry Mirrors -> Official Registry (严格锁定版本标签，杜绝旧版 :latest 缓存串包)
    if [ "$_cpdi_loaded" -eq 0 ] && [ "$_cpdi_offline" -ne 1 ]; then
        for _cpdi_reg in \
            "docker.1ms.green/fyasshole/cubex:${_cpdi_tag_ver}" \
            "docker.xuanyuan.me/fyasshole/cubex:${_cpdi_tag_ver}" \
            "m.daocloud.io/docker.io/fyasshole/cubex:${_cpdi_tag_ver}" \
            "fyasshole/cubex:${_cpdi_tag_ver}" \
            "ghcr.io/zyeyefyass/cubex:${_cpdi_tag_ver}"
        do
            msg "${CYAN}   -> 尝试拉取精确版本镜像: ${_cpdi_reg} ...${NC}"
            _cpdi_pull_ok=0
            if command -v timeout >/dev/null 2>&1; then
                if timeout 1 true >/dev/null 2>&1; then
                    timeout 45 docker pull "$_cpdi_reg" >/dev/null 2>&1 && _cpdi_pull_ok=1
                else
                    timeout -t 45 docker pull "$_cpdi_reg" >/dev/null 2>&1 && _cpdi_pull_ok=1
                fi
            else
                docker pull "$_cpdi_reg" >/dev/null 2>&1 && _cpdi_pull_ok=1
            fi
            if [ "$_cpdi_pull_ok" -eq 1 ]; then
                docker tag "$_cpdi_reg" "$_cpdi_exact_target" 2>/dev/null || true
                docker tag "$_cpdi_reg" "fyasshole/cubex:latest" 2>/dev/null || true
                docker tag "$_cpdi_reg" "cubex:latest" 2>/dev/null || true
                docker tag "$_cpdi_reg" "$_cpdi_target" 2>/dev/null || true
                if docker image inspect "$_cpdi_target" >/dev/null 2>&1; then
                    msg "${GREEN}   ✓ 精确版本镜像拉取就绪: ${_cpdi_reg} -> ${_cpdi_target}${NC}"
                    _cpdi_loaded=1
                    break
                fi
            fi
        done
    fi

    # 3. GitHub Release .tar.gz via domestic mirrors
    if [ "$_cpdi_loaded" -eq 0 ] && [ "$_cpdi_offline" -ne 1 ]; then
        msg "${YELLOW}   -> 在线 Registry 拉取受阻或加速站尚未同步 ${_cpdi_tag_ver}，切换为 GitHub Release 离线镜像包下载...${NC}"
        cubex_resolve_latest_tag "$_cpdi_ver"
        _cpdi_tag_ver="${REL_TAG:-${_cpdi_tag_ver}}"
        _cpdi_exact_target="fyasshole/cubex:${_cpdi_tag_ver}"
        _cpdi_tmp_tar="/tmp/cubex-docker-${_cpdi_arch}.tar.gz"
        _cpdi_raw_url="https://github.com/zyeyefyass/CubeX/releases/download/${REL_TAG}/CubeX-${REL_TAG}-docker-${_cpdi_arch}.tar.gz"
        if cubex_download_with_mirrors "$_cpdi_raw_url" "$_cpdi_tmp_tar" "gzip_is_valid" "1200" "1"; then
            _cpdi_load_out=$(docker load -i "$_cpdi_tmp_tar" 2>&1) && _cpdi_load_rc=0 || _cpdi_load_rc=$?
            if [ "$_cpdi_load_rc" -eq 0 ]; then
                rm -f "$_cpdi_tmp_tar"
                _cpdi_tag=$(_cubex_extract_loaded_image_ref "$_cpdi_load_out" || true)
                if [ -z "$_cpdi_tag" ]; then
                    _cpdi_tag=$(docker images --format '{{.Repository}}:{{.Tag}}' | grep -E "^(cubex|fyasshole/cubex|ghcr\.io/zyeyefyass/cubex):(${_cpdi_tag_ver}|latest)$" | head -n 1 || true)
                fi
                if [ -n "$_cpdi_tag" ]; then
                    docker tag "$_cpdi_tag" "$_cpdi_exact_target" 2>/dev/null || true
                    docker tag "$_cpdi_tag" "fyasshole/cubex:latest" 2>/dev/null || true
                    docker tag "$_cpdi_tag" "cubex:latest" 2>/dev/null || true
                    docker tag "$_cpdi_tag" "$_cpdi_target" 2>/dev/null || true
                fi
                docker image inspect "$_cpdi_target" >/dev/null 2>&1 && _cpdi_loaded=1
            fi
        fi
        rm -f "$_cpdi_tmp_tar" 2>/dev/null || true
    fi

    # 4. Offline mode fallback: reuse preloaded local image if already present (prefer exact version)
    if [ "$_cpdi_loaded" -eq 0 ] && [ "$_cpdi_offline" -eq 1 ]; then
        _cpdi_tag=""
        for _cpdi_cand in "$_cpdi_exact_target" "$_cpdi_target" "fyasshole/cubex:latest" "cubex:latest"; do
            if [ -n "$_cpdi_cand" ] && docker image inspect "$_cpdi_cand" >/dev/null 2>&1; then
                _cpdi_tag="$_cpdi_cand"
                break
            fi
        done
        if [ -n "$_cpdi_tag" ]; then
            docker tag "$_cpdi_tag" "$_cpdi_exact_target" 2>/dev/null || true
            docker tag "$_cpdi_tag" "fyasshole/cubex:latest" 2>/dev/null || true
            docker tag "$_cpdi_tag" "cubex:latest" 2>/dev/null || true
            docker tag "$_cpdi_tag" "$_cpdi_target" 2>/dev/null || true
            docker image inspect "$_cpdi_target" >/dev/null 2>&1 && _cpdi_loaded=1
        fi
    fi

    [ "$_cpdi_loaded" -eq 1 ]
}

cubex_write_unix_uninstaller() {
    _cwuu_dir="$1"
    _cwuu_mode="${2:-native}"
    _cwuu_cname="${3:-cubex}"
    _cwuu_manifest="${4:-}"
    [ -n "$_cwuu_dir" ] || return 1
    mkdir -p "$_cwuu_dir"
    cat <<EOF > "${_cwuu_dir}/uninstall.sh"
#!/bin/sh
set -e
PURGE_DATA=0
for _ua in "\$@"; do
    case "\$_ua" in
        --purge) PURGE_DATA=1 ;;
        -h|--help)
            printf '%s\n' "Usage: sh uninstall.sh [--purge]"
            exit 0
            ;;
    esac
done
[ "\$(id -u)" -eq 0 ] || { printf '%s\n' "Error: uninstall.sh must be run as root." >&2; exit 1; }
INSTALL_DIR="${_cwuu_dir}"
DEPLOY_MODE="${_cwuu_mode}"
CONTAINER_NAME="${_cwuu_cname}"
MANIFEST_HINT="${_cwuu_manifest}"
EOF
    cat <<'EOF' >> "${_cwuu_dir}/uninstall.sh"
_u_manifest=""
for _mc in "$MANIFEST_HINT" "${INSTALL_DIR}/install.manifest.json" "${INSTALL_DIR}/store/install.manifest.json"; do
    if [ -n "$_mc" ] && [ -f "$_mc" ]; then
        _u_manifest="$_mc"
        break
    fi
done
if [ -n "$_u_manifest" ]; then
    _m_idir=$(sed -n 's/.*"install_dir"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_u_manifest" 2>/dev/null | head -n 1 || true)
    _m_method=$(sed -n 's/.*"deploy_method"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_u_manifest" 2>/dev/null | head -n 1 || true)
    if [ -n "$_m_idir" ] && [ "$_m_idir" != "/" ] && [ "$_m_idir" != "/app" ] && [ -d "$_m_idir" ]; then
        INSTALL_DIR="$_m_idir"
    fi
    [ -n "$_m_method" ] && DEPLOY_MODE="$_m_method"
fi
if [ -z "$INSTALL_DIR" ] || [ "$INSTALL_DIR" = "/" ]; then
    printf '%s\n' "Error: refusing invalid INSTALL_DIR='$INSTALL_DIR'." >&2
    exit 1
fi
if command -v docker >/dev/null 2>&1; then
    if [ -f "${INSTALL_DIR}/docker-compose.yml" ]; then
        (cd "$INSTALL_DIR" && (docker compose down >/dev/null 2>&1 || docker-compose down >/dev/null 2>&1 || true))
    fi
    docker stop "$CONTAINER_NAME" >/dev/null 2>&1 || true
    docker rm "$CONTAINER_NAME" >/dev/null 2>&1 || true
fi
if command -v systemctl >/dev/null 2>&1; then
    systemctl stop cubex cubexd >/dev/null 2>&1 || true
    systemctl disable cubex cubexd >/dev/null 2>&1 || true
    rm -f /etc/systemd/system/cubex.service /etc/systemd/system/cubexd.service 2>/dev/null || true
    systemctl daemon-reload >/dev/null 2>&1 || true
fi
if command -v rc-service >/dev/null 2>&1 || [ -f /etc/init.d/cubex ] || [ -f /etc/init.d/cubexd ]; then
    rc-service cubex stop >/dev/null 2>&1 || true
    rc-service cubexd stop >/dev/null 2>&1 || true
    rc-update del cubex default >/dev/null 2>&1 || true
    rc-update del cubexd default >/dev/null 2>&1 || true
    rm -f /etc/init.d/cubex /etc/init.d/cubexd 2>/dev/null || true
fi
pkill -x cubexd >/dev/null 2>&1 || killall cubexd >/dev/null 2>&1 || true
pkill -x mihomo >/dev/null 2>&1 || killall mihomo >/dev/null 2>&1 || true
pkill -x sing-box >/dev/null 2>&1 || killall sing-box >/dev/null 2>&1 || true
rm -f /usr/local/bin/cubex /usr/bin/cubex /etc/sysctl.d/99-cubex.conf 2>/dev/null || true
if command -v nft >/dev/null 2>&1; then
    nft delete table inet cubex >/dev/null 2>&1 || true
    nft delete table inet cubex_symbiotic >/dev/null 2>&1 || true
fi
if command -v ip >/dev/null 2>&1; then
    while ip rule del table 2022 >/dev/null 2>&1; do :; done
    for _u_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        while ip rule del iif "$_u_tdev" >/dev/null 2>&1; do :; done
    done
    for _u_pref in $(ip rule show 2>/dev/null | awk -F: '/suppress_prefixlength 0|from all nop/ {gsub(/^[[:space:]]+/,"",$1); if ($1+0 >= 9000 && $1+0 <= 9020) print $1}'); do
        ip rule del pref "$_u_pref" >/dev/null 2>&1 || true
    done
    while ip -6 rule del table 2022 >/dev/null 2>&1; do :; done
    for _u_pref6 in $(ip -6 rule show 2>/dev/null | awk -F: '/suppress_prefixlength 0|from all nop/ {gsub(/^[[:space:]]+/,"",$1); if ($1+0 >= 9000 && $1+0 <= 9020) print $1}'); do
        ip -6 rule del pref "$_u_pref6" >/dev/null 2>&1 || true
    done
    ip route flush table 2022 >/dev/null 2>&1 || true
    ip -6 route flush table 2022 >/dev/null 2>&1 || true
    for _u_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        for _u_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            ip route del "$_u_cidr" dev "$_u_tdev" >/dev/null 2>&1 || true
        done
        ip -6 route del fc00::/18 dev "$_u_tdev" >/dev/null 2>&1 || true
        ip link del "$_u_tdev" >/dev/null 2>&1 || true
    done
    for _u_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        ip route del "$_u_cidr" >/dev/null 2>&1 || true
    done
    ip -6 route del fc00::/18 >/dev/null 2>&1 || true
fi
rm -rf /run/cubex 2>/dev/null || true
if command -v conntrack >/dev/null 2>&1; then
    for _u_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        conntrack -D -d "$_u_ct" >/dev/null 2>&1 || true
        conntrack -D -s "$_u_ct" >/dev/null 2>&1 || true
    done
fi
if command -v iptables >/dev/null 2>&1; then
    while iptables -t nat -C POSTROUTING -j MASQUERADE >/dev/null 2>&1; do
        iptables -t nat -D POSTROUTING -j MASQUERADE >/dev/null 2>&1 || break
    done
    iptables -t nat -D OUTPUT -p udp --dport 53 -j CUBEX_DNS >/dev/null 2>&1 || true
    iptables -t nat -F CUBEX_DNS >/dev/null 2>&1 || true
    iptables -t nat -X CUBEX_DNS >/dev/null 2>&1 || true
fi
if [ -f /etc/resolv.conf ] && [ ! -L /etc/resolv.conf ]; then
    _u_ns=$(awk '/^[[:space:]]*nameserver[[:space:]]+/ {print $2}' /etc/resolv.conf 2>/dev/null || true)
    _u_ext=$(printf '%s\n' "$_u_ns" | grep -Ev '^(127\.0\.0\.1|::1)?$' || true)
    if [ -n "$_u_ns" ] && [ -z "$_u_ext" ]; then
        _u_gw=$(ip route show default 2>/dev/null | awk '/default/ {print $3; exit}' || true)
        {
            [ -n "$_u_gw" ] && printf 'nameserver %s\n' "$_u_gw"
            printf 'nameserver 223.5.5.5\nnameserver 119.29.29.29\n'
        } > /etc/resolv.conf 2>/dev/null || true
    fi
fi
rm -rf "${INSTALL_DIR}/bin" 2>/dev/null || true
rm -f "${INSTALL_DIR}/meta.json" "${INSTALL_DIR}/uninstall.sh" "${INSTALL_DIR}/install.manifest.json" "${INSTALL_DIR}/store/install.manifest.json" 2>/dev/null || true
if [ "$PURGE_DATA" -eq 1 ]; then
    for _u_netcfg in /etc/dhcpcd.conf /etc/dhcp/dhclient.conf; do
        if [ -f "$_u_netcfg" ] && grep -q '# cubex-managed' "$_u_netcfg" 2>/dev/null; then
            if awk 'BEGIN{skip=0} skip==1{skip=0; next} /^# cubex-managed-next$/{skip=1; next} /# cubex-managed/{next} {print}' "$_u_netcfg" > "${_u_netcfg}.cubex_tmp" 2>/dev/null; then
                mv "${_u_netcfg}.cubex_tmp" "$_u_netcfg" 2>/dev/null || rm -f "${_u_netcfg}.cubex_tmp" 2>/dev/null || true
            else
                rm -f "${_u_netcfg}.cubex_tmp" 2>/dev/null || true
            fi
        fi
        rm -f "${_u_netcfg}.cubex.bak" 2>/dev/null || true
    done
    if [ -f /etc/resolv.conf.cubex.bak ]; then
        if [ -f /etc/resolv.conf ] && [ ! -L /etc/resolv.conf ] && grep -q '# cubex-managed' /etc/resolv.conf 2>/dev/null; then
            mv -f /etc/resolv.conf.cubex.bak /etc/resolv.conf 2>/dev/null || true
        fi
        rm -f /etc/resolv.conf.cubex.bak 2>/dev/null || true
    fi
    _u_resolved_changed=0
    for _u_resdrop in /etc/systemd/resolved.conf.d/99-cubex.conf /etc/systemd/resolved.conf.d/99-cubex-dns.conf; do
        if [ -f "$_u_resdrop" ]; then
            rm -f "$_u_resdrop" 2>/dev/null || true
            _u_resolved_changed=1
        fi
    done
    if [ "$_u_resolved_changed" -eq 1 ]; then
        if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet systemd-resolved 2>/dev/null; then
            systemctl restart systemd-resolved >/dev/null 2>&1 || true
        fi
    fi
    if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet dhcpcd 2>/dev/null; then
        systemctl reload-or-restart dhcpcd >/dev/null 2>&1 || true
    fi
    rm -rf "${INSTALL_DIR}/store" "${INSTALL_DIR}/data" "${INSTALL_DIR}/etc" "${INSTALL_DIR}/rules" "${INSTALL_DIR}/logs" "${INSTALL_DIR}/docker-compose.yml" 2>/dev/null || true
    rm -f "${INSTALL_DIR}/README.md" "${INSTALL_DIR}/LICENSE" "${INSTALL_DIR}/install.sh" /var/log/cubex.log /var/log/cubex.err /var/log/cubexd.log /var/log/cubexd.err 2>/dev/null || true
    if [ -L /opt/CubeX ]; then
        _link_target=$(readlink /opt/CubeX 2>/dev/null || true)
        [ "$_link_target" = "$INSTALL_DIR" ] && rm -f /opt/CubeX 2>/dev/null || true
    fi
    rmdir "${INSTALL_DIR}" 2>/dev/null || true
    printf '%s\n' "[CubeX] Uninstall complete (persistent config and data purged)."
else
    rmdir "${INSTALL_DIR}" 2>/dev/null || true
    printf '%s\n' "[CubeX] Uninstall complete. Persistent config/data preserved in ${INSTALL_DIR} (pass --purge to delete)."
fi
EOF
    chmod 755 "${_cwuu_dir}/uninstall.sh" 2>/dev/null || true
}

_cubex_exec_uninstaller() {
    _ceu_sh="$1"
    _ceu_purge="${2:-0}"
    if [ "$_ceu_purge" -eq 1 ]; then
        exec sh "$_ceu_sh" --purge
    else
        exec sh "$_ceu_sh"
    fi
}

_cubex_resolve_host_dir_from_manifest() {
    _crhm_mf="$1"
    _crhm_parent=$(dirname "$_crhm_mf")
    _crhm_base=$(basename "$_crhm_parent")
    if [ "$_crhm_base" = "store" ]; then
        _crhm_grand=$(dirname "$_crhm_parent")
        if [ -f "${_crhm_grand}/docker-compose.yml" ] || [ -f "${_crhm_grand}/uninstall.sh" ] || [ -d "${_crhm_grand}/bin" ]; then
            printf '%s\n' "$_crhm_grand"
            return 0
        fi
    fi
    _crhm_idir=$(cubex_manifest_get "$_crhm_mf" "install_dir")
    if [ -n "$_crhm_idir" ] && [ "$_crhm_idir" != "/" ] && [ "$_crhm_idir" != "/app" ] && [ -d "$_crhm_idir" ]; then
        printf '%s\n' "$_crhm_idir"
        return 0
    fi
    printf '%s\n' "$_crhm_parent"
}

cubex_run_uninstall() {
    _cru_plat="$1"
    _cru_dir="${2:-}"
    _cru_purge="${3:-0}"

    if [ "$(id -u)" -ne 0 ]; then
        msg "${RED}❌ 错误: 卸载操作需要 root 超级用户权限。${NC}"
        exit 1
    fi

    if [ "$_cru_plat" = "pve" ]; then
        run_platform_pve_uninstall
        return 0
    fi

    # 1. Manifest-first discovery when explicit --dir or platform default has install.manifest.json
    if [ -n "$_cru_dir" ]; then
        for _cru_dmf in "${_cru_dir}/install.manifest.json" "${_cru_dir}/store/install.manifest.json"; do
            if [ -f "$_cru_dmf" ]; then
                _cru_hdir=$(_cubex_resolve_host_dir_from_manifest "$_cru_dmf")
                _cru_method=$(cubex_manifest_get "$_cru_dmf" "deploy_method")
                [ -f "${_cru_hdir}/uninstall.sh" ] && _cubex_exec_uninstaller "${_cru_hdir}/uninstall.sh" "$_cru_purge"
                cubex_write_unix_uninstaller "$_cru_hdir" "${_cru_method:-native}" "cubex" "$_cru_dmf"
                _cubex_exec_uninstaller "${_cru_hdir}/uninstall.sh" "$_cru_purge"
            fi
        done
        if [ -f "${_cru_dir}/uninstall.sh" ]; then
            _cubex_exec_uninstaller "${_cru_dir}/uninstall.sh" "$_cru_purge"
        fi
    fi

    # 2. Platform-scoped install.manifest.json + uninstall.sh discovery
    _cru_cands=""
    case "$_cru_plat" in
        openwrt-docker|openwrt)
            _cru_cands="/etc/cubex /opt/cubex"
            ;;
        fnos)
            _cru_cands="/vol1/1000/docker/cubex /vol1/1000/cubex $(cubex_resolve_fnos_dir) /vol1/@appdata/cubex"
            ;;
        *)
            _cru_cands="/opt/cubex /opt/CubeX /etc/cubex /vol1/1000/docker/cubex /vol1/1000/cubex $(cubex_resolve_fnos_dir) /vol1/@appdata/cubex"
            ;;
    esac

    for _cru_base in $_cru_cands; do
        [ -n "$_cru_base" ] || continue
        for _cru_mf in "${_cru_base}/install.manifest.json" "${_cru_base}/store/install.manifest.json"; do
            if [ -f "$_cru_mf" ]; then
                _cru_hdir=$(_cubex_resolve_host_dir_from_manifest "$_cru_mf")
                _cru_method=$(cubex_manifest_get "$_cru_mf" "deploy_method")
                [ -f "${_cru_hdir}/uninstall.sh" ] && _cubex_exec_uninstaller "${_cru_hdir}/uninstall.sh" "$_cru_purge"
                cubex_write_unix_uninstaller "$_cru_hdir" "${_cru_method:-native}" "cubex" "$_cru_mf"
                _cubex_exec_uninstaller "${_cru_hdir}/uninstall.sh" "$_cru_purge"
            fi
        done
        if [ -f "${_cru_base}/uninstall.sh" ]; then
            _cubex_exec_uninstaller "${_cru_base}/uninstall.sh" "$_cru_purge"
        fi
    done

    # 3. Second-pass purge/cleanup when uninstall.sh was already removed (idempotent re-uninstall)
    if [ -n "$_cru_dir" ] && [ -d "$_cru_dir" ]; then
        cubex_write_unix_uninstaller "$_cru_dir" "native" "cubex"
        _cubex_exec_uninstaller "${_cru_dir}/uninstall.sh" "$_cru_purge"
    fi
    for _cru_base in $_cru_cands; do
        [ -n "$_cru_base" ] && [ -d "$_cru_base" ] || continue
        if [ -d "${_cru_base}/store" ] || [ -d "${_cru_base}/data" ] || [ -d "${_cru_base}/etc" ] || [ -f "${_cru_base}/docker-compose.yml" ]; then
            cubex_write_unix_uninstaller "$_cru_base" "native" "cubex"
            _cubex_exec_uninstaller "${_cru_base}/uninstall.sh" "$_cru_purge"
        fi
    done

    # Fallback idempotent cleanup if uninstall.sh was not previously written
    _cru_fallback_dir="${_cru_dir:-/opt/cubex}"
    cubex_write_unix_uninstaller "$_cru_fallback_dir" "native" "cubex"
    _cubex_exec_uninstaller "${_cru_fallback_dir}/uninstall.sh" "$_cru_purge"
}

detect_host_topology_and_platform() {
    DETECTED_HOST="linux"
    DETECTED_HOST_NAME="Linux 通用宿主环境"
    DEFAULT_INSTALL_DIR="/opt/cubex"

    IS_CONTAINER=0
    if [ -f "/.dockerenv" ] || [ -f "/run/.containerenv" ]; then
        IS_CONTAINER=1
    elif command -v systemd-detect-virt >/dev/null 2>&1; then
        _dht_virt=$(systemd-detect-virt 2>/dev/null || true)
        case "$_dht_virt" in
            lxc|docker|podman|openvz|container) IS_CONTAINER=1 ;;
        esac
    elif grep -qaE 'container=(lxc|docker|podman)' /proc/1/environ 2>/dev/null || grep -qE '/(lxc|docker)/' /proc/1/cgroup 2>/dev/null; then
        IS_CONTAINER=1
    fi

    if [ -f "/etc/fnos-release" ] || [ -d "/usr/trim" ] || grep -qi "fnos" /etc/os-release 2>/dev/null; then
        DETECTED_HOST="fnos"
        DETECTED_HOST_NAME="飞牛 fnOS 专属 NAS 环境"
        DEFAULT_INSTALL_DIR=$(cubex_resolve_fnos_dir)
    elif [ -n "${ROUTEROS:-}" ] || [ -d "/nova" ] || grep -qi "routeros" /etc/os-release 2>/dev/null; then
        DETECTED_HOST="routeros"
        DETECTED_HOST_NAME="MikroTik RouterOS v7.x 容器沙盒"
        DEFAULT_INSTALL_DIR="/app"
    elif [ "$IS_CONTAINER" -eq 0 ] && { [ -d "/etc/pve" ] || command -v pveversion >/dev/null 2>&1; }; then
        DETECTED_HOST="pve"
        DETECTED_HOST_NAME="Proxmox VE (PVE) 物理宿主机"
        DEFAULT_INSTALL_DIR="/opt/cubex"
    elif [ -f "/etc/istoreos_version" ] || [ -f "/etc/openwrt_release" ]; then
        DETECTED_HOST="openwrt"
        if [ -f "/etc/istoreos_version" ]; then
            DETECTED_HOST_NAME="iStoreOS 软路由环境"
        else
            DETECTED_HOST_NAME="OpenWrt 软路由环境"
        fi
        DEFAULT_INSTALL_DIR="/opt/cubex"
    fi

    DEFAULT_GW=$(ip route show default 2>/dev/null | awk '/default/ {print $3}' | head -n 1)
    IS_IKUAI_GATEWAY=0
    IS_IKUAI_HOST=0

    if [ -n "$DEFAULT_GW" ]; then
        GW_PROBE=""
        GW_BODY=""
        if command -v curl >/dev/null 2>&1; then
            GW_PROBE=$(curl -s -m 2 -I "http://$DEFAULT_GW/" 2>/dev/null || true)
            GW_BODY=$(curl -s -m 2 "http://$DEFAULT_GW/" 2>/dev/null || true)
        elif command -v wget >/dev/null 2>&1; then
            GW_BODY=$(wget -q -T 2 -O - "http://$DEFAULT_GW/" 2>/dev/null || true)
        fi
        if printf '%s %s\n' "$GW_PROBE" "$GW_BODY" | grep -qi "ikuai"; then
            IS_IKUAI_GATEWAY=1
        fi
    fi

    if [ "$IS_IKUAI_GATEWAY" -eq 1 ]; then
        if [ -f "/.dockerenv" ] || [ -f "/run/.containerenv" ]; then
            IS_IKUAI_HOST=1
            DETECTED_HOST="ikuai_docker"
            DETECTED_HOST_NAME="爱快 iKuai Docker 插件沙盒容器"
        elif [ "$DETECTED_HOST" = "linux" ]; then
            VIRT_TYPE=""
            if command -v systemd-detect-virt >/dev/null 2>&1; then
                VIRT_TYPE=$(systemd-detect-virt 2>/dev/null || true)
            fi
            if [ "$VIRT_TYPE" = "kvm" ] || [ "$VIRT_TYPE" = "qemu" ] || grep -qi "qemu" /sys/class/dmi/id/sys_vendor 2>/dev/null; then
                IS_IKUAI_HOST=1
                DETECTED_HOST="ikuai_vm"
                DETECTED_HOST_NAME="爱快 iKuai 内置 KVM 虚拟机"
            fi
        fi
    fi
}

cubex_detect_memory_tier() {
    _cdmt_kb=0
    if [ -r /sys/fs/cgroup/memory.max ]; then
        _cdmt_cg2=$(cat /sys/fs/cgroup/memory.max 2>/dev/null | tr -d ' \r\n' || true)
        case "$_cdmt_cg2" in
            ''|max|*[!0-9]*) ;;
            *)
                _cdmt_v=$((_cdmt_cg2 / 1024))
                if [ "$_cdmt_v" -gt 0 ]; then
                    _cdmt_kb="$_cdmt_v"
                fi
                ;;
        esac
    fi
    if [ -r /sys/fs/cgroup/memory/memory.limit_in_bytes ]; then
        _cdmt_cg1=$(cat /sys/fs/cgroup/memory/memory.limit_in_bytes 2>/dev/null | tr -d ' \r\n' || true)
        case "$_cdmt_cg1" in
            ''|*[!0-9]*) ;;
            *)
                if [ "${#_cdmt_cg1}" -lt 15 ]; then
                    _cdmt_v=$((_cdmt_cg1 / 1024))
                    if [ "$_cdmt_v" -gt 0 ] && { [ "$_cdmt_kb" -eq 0 ] || [ "$_cdmt_v" -lt "$_cdmt_kb" ]; }; then
                        _cdmt_kb="$_cdmt_v"
                    fi
                fi
                ;;
        esac
    fi
    if [ -r /proc/meminfo ]; then
        _cdmt_proc=$(awk '/^MemTotal:/ {print $2; exit}' /proc/meminfo 2>/dev/null || true)
        case "$_cdmt_proc" in
            ''|*[!0-9]*) ;;
            *)
                if [ "$_cdmt_proc" -gt 0 ] && { [ "$_cdmt_kb" -eq 0 ] || [ "$_cdmt_proc" -lt "$_cdmt_kb" ]; }; then
                    _cdmt_kb="$_cdmt_proc"
                fi
                ;;
        esac
    fi
    if [ "$_cdmt_kb" -le 0 ]; then
        _cdmt_kb=1048576
    fi
    TOTAL_MEM_KB="$_cdmt_kb"
    if [ "$TOTAL_MEM_KB" -le 300000 ]; then
        HOST_GOMEMLIMIT="64MiB"
        HOST_GOGC="50"
    elif [ "$TOTAL_MEM_KB" -le 600000 ]; then
        HOST_GOMEMLIMIT="120MiB"
        HOST_GOGC="50"
    elif [ "$TOTAL_MEM_KB" -le 1500000 ]; then
        HOST_GOMEMLIMIT="256MiB"
        HOST_GOGC="80"
    elif [ "$TOTAL_MEM_KB" -le 3000000 ]; then
        HOST_GOMEMLIMIT="512MiB"
        HOST_GOGC="100"
    else
        HOST_GOMEMLIMIT="1024MiB"
        HOST_GOGC="100"
    fi
}

apply_linux_netstack_tuning() {
    cubex_detect_memory_tier

    sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true
    sysctl -w net.ipv6.conf.all.forwarding=1 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.conf.default.rp_filter=0 >/dev/null 2>&1 || true
    CUBEX_IP_FORWARD_PERSISTED=0
    if [ -d /etc/sysctl.d ] || mkdir -p /etc/sysctl.d 2>/dev/null; then
        if {
            printf '# CubeX managed IPv4/IPv6 transparent gateway sysctl baseline\n'
            printf 'net.ipv4.ip_forward=1\n'
            printf 'net.ipv6.conf.all.forwarding=1\n'
            printf 'net.ipv4.conf.all.rp_filter=0\n'
            printf 'net.ipv4.conf.default.rp_filter=0\n'
        } > /etc/sysctl.d/99-cubex.conf 2>/dev/null; then
            CUBEX_IP_FORWARD_PERSISTED=1
            sysctl -p /etc/sysctl.d/99-cubex.conf >/dev/null 2>&1 || true
        fi
    fi
    CUBEX_IP_FORWARD_VALUE=$(cat /proc/sys/net/ipv4/ip_forward 2>/dev/null | tr -d ' \t\r\n' || echo "")
    if [ "$TOTAL_MEM_KB" -le 600000 ]; then
        sysctl -w net.core.somaxconn=4096 >/dev/null 2>&1 || true
        sysctl -w net.core.netdev_max_backlog=8192 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_rmem="4096 87380 4194304" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_wmem="4096 65536 4194304" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_syn_backlog=4096 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_tw_buckets=65536 >/dev/null 2>&1 || true
    elif [ "$TOTAL_MEM_KB" -le 1500000 ]; then
        sysctl -w net.core.somaxconn=8192 >/dev/null 2>&1 || true
        sysctl -w net.core.netdev_max_backlog=16384 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_rmem="8192 262144 8388608" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_wmem="8192 262144 8388608" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_syn_backlog=8192 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_tw_buckets=262144 >/dev/null 2>&1 || true
    elif [ "$TOTAL_MEM_KB" -le 3000000 ]; then
        sysctl -w net.core.somaxconn=12288 >/dev/null 2>&1 || true
        sysctl -w net.core.netdev_max_backlog=24576 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_rmem="16384 524288 16777216" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_wmem="16384 524288 16777216" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_syn_backlog=12288 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_tw_buckets=524288 >/dev/null 2>&1 || true
    else
        sysctl -w net.core.somaxconn=16384 >/dev/null 2>&1 || true
        sysctl -w net.core.netdev_max_backlog=32768 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_rmem="16384 1048576 33554432" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_wmem="16384 1048576 33554432" >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_syn_backlog=16384 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_max_tw_buckets=1440000 >/dev/null 2>&1 || true
    fi
    sysctl -w net.ipv4.ip_local_port_range="10240 65535" >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_window_scaling=1 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_timestamps=1 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_sack=1 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_fastopen=3 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_slow_start_after_idle=0 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_fin_timeout=10 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_tw_reuse=1 >/dev/null 2>&1 || true

    if modprobe tcp_bbr >/dev/null 2>&1; then
        sysctl -w net.core.default_qdisc=fq >/dev/null 2>&1 || true
        sysctl -w net.ipv4.tcp_congestion_control=bbr >/dev/null 2>&1 || true
    fi

    if [ "$IS_IKUAI_GATEWAY" -eq 1 ] || [ "$IS_IKUAI_HOST" -eq 1 ]; then
        msg "${PURPLE}🚀 [爱快专属优化] 检测到爱快环境，正在注入爱快旁路四项底层加固...${NC}"
        sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.default.rp_filter=0 >/dev/null 2>&1 || true
        for _alnt_dev in /proc/sys/net/ipv4/conf/*; do
            [ -d "$_alnt_dev" ] && echo 0 > "$_alnt_dev/rp_filter" 2>/dev/null || true
        done
        sysctl -w net.ipv4.conf.all.arp_ignore=1 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.all.arp_announce=2 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.default.arp_ignore=1 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.default.arp_announce=2 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.all.send_redirects=0 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.default.send_redirects=0 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.all.accept_redirects=0 >/dev/null 2>&1 || true
        sysctl -w net.ipv4.conf.default.accept_redirects=0 >/dev/null 2>&1 || true
        if command -v iptables >/dev/null 2>&1; then
            iptables -t mangle -C POSTROUTING -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || \
            iptables -t mangle -A POSTROUTING -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || true
        fi
        msg "${GREEN}  ✓ 爱快非对称路由直通 (rp_filter=0) 已生效${NC}"
        msg "${GREEN}  ✓ 爱快 ARP 抑风暴与防漂移 (arp_ignore=1/arp_announce=2) 已就绪${NC}"
        msg "${GREEN}  ✓ 爱快 PPPoE 自动 MSS 钳制已加载 (解决网页与测速截断卡顿)${NC}"
        msg "${GREEN}  ✓ 爱快 ICMP 环路抑制已就绪${NC}"
    fi

    if [ ! -c /dev/net/tun ]; then
        mkdir -p /dev/net 2>/dev/null || true
        mknod /dev/net/tun c 10 200 2>/dev/null || true
        chmod 666 /dev/net/tun 2>/dev/null || true
    fi
    modprobe tun 2>/dev/null || true
}

check_resolv_self_loop() {
    RESOLV_LOOP_MATCHES=""
    RESOLV_SAFE_GW="${DEFAULT_GW:-223.5.5.5}"
    if [ "$RESOLV_SAFE_GW" = "$LOCAL_IP" ] || [ -z "$RESOLV_SAFE_GW" ]; then
        RESOLV_SAFE_GW="223.5.5.5"
    fi
    if [ -r /etc/resolv.conf ]; then
        HOST_ALL_IPS=$(ip -o addr show 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | tr '\n' ' ')
        RESOLV_NAMESERVERS=$(awk '/^[[:space:]]*nameserver[[:space:]]+/ {print $2}' /etc/resolv.conf 2>/dev/null || true)
        for _crsl_ns in $RESOLV_NAMESERVERS; do
            _crsl_clean="${_crsl_ns%%#*}"
            _crsl_nozone="${_crsl_clean%%%*}"
            case "$_crsl_nozone" in
                127.*|::1|0.0.0.0|::|"$LOCAL_IP")
                    RESOLV_LOOP_MATCHES="${RESOLV_LOOP_MATCHES} ${_crsl_clean}"
                    ;;
                *)
                    for _crsl_hip in $HOST_ALL_IPS; do
                        if [ "$_crsl_nozone" = "$_crsl_hip" ]; then
                            RESOLV_LOOP_MATCHES="${RESOLV_LOOP_MATCHES} ${_crsl_clean}"
                            break
                        fi
                    done
                    ;;
            esac
        done
    fi
}

_cadf_backup_once() {
    _cbo_file="$1"
    if [ -f "$_cbo_file" ] && [ ! -e "${_cbo_file}.cubex.bak" ]; then
        cp -p "$_cbo_file" "${_cbo_file}.cubex.bak" 2>/dev/null || cp "$_cbo_file" "${_cbo_file}.cubex.bak" 2>/dev/null || true
    fi
}

cubex_apply_dns_self_loop_fix() {
    _cadf_gw="${RESOLV_SAFE_GW:-${DEFAULT_GW:-223.5.5.5}}"
    if [ "$_cadf_gw" = "$LOCAL_IP" ] || [ -z "$_cadf_gw" ]; then
        _cadf_gw="223.5.5.5"
    fi
    _cadf_changed=0

    if [ -f /etc/dhcpcd.conf ] || command -v dhcpcd >/dev/null 2>&1; then
        if [ -f /etc/dhcpcd.conf ] && grep -Eq '^[[:space:]]*nohook[[:space:]].*resolv\.conf' /etc/dhcpcd.conf 2>/dev/null; then
            msg "${CYAN}  ℹ️  /etc/dhcpcd.conf 已包含 nohook resolv.conf，跳过重复追加。${NC}"
        elif [ -f /etc/dhcpcd.conf ] && grep -Fq '# cubex-managed' /etc/dhcpcd.conf 2>/dev/null; then
            msg "${CYAN}  ℹ️  /etc/dhcpcd.conf 已存在 # cubex-managed 标记，跳过重复追加。${NC}"
        else
            _cadf_backup_once /etc/dhcpcd.conf
            if printf '\n# cubex-managed-next\nnohook resolv.conf\n' >> /etc/dhcpcd.conf 2>/dev/null; then
                msg "${GREEN}  ✓ 已幂等写入 /etc/dhcpcd.conf (nohook resolv.conf # cubex-managed)${NC}"
                _cadf_changed=1
                if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet dhcpcd 2>/dev/null; then
                    systemctl reload-or-restart dhcpcd >/dev/null 2>&1 || true
                elif command -v service >/dev/null 2>&1; then
                    service dhcpcd restart >/dev/null 2>&1 || true
                fi
            else
                msg "${YELLOW}  ⚠️  无法写入 /etc/dhcpcd.conf，请手动按指引配置。${NC}"
            fi
        fi
    fi

    if [ -f /etc/dhcp/dhclient.conf ] || { command -v dhclient >/dev/null 2>&1 && [ -d /etc/dhcp ]; }; then
        if [ -f /etc/dhcp/dhclient.conf ] && grep -Eq '^[[:space:]]*supersede[[:space:]]+domain-name-servers' /etc/dhcp/dhclient.conf 2>/dev/null; then
            msg "${CYAN}  ℹ️  /etc/dhcp/dhclient.conf 已配置 supersede domain-name-servers，跳过重复追加。${NC}"
        elif [ -f /etc/dhcp/dhclient.conf ] && grep -Fq '# cubex-managed' /etc/dhcp/dhclient.conf 2>/dev/null; then
            msg "${CYAN}  ℹ️  /etc/dhcp/dhclient.conf 已存在 # cubex-managed 标记，跳过重复追加。${NC}"
        else
            _cadf_backup_once /etc/dhcp/dhclient.conf
            if printf '\n# cubex-managed-next\nsupersede domain-name-servers %s, 223.5.5.5;\n' "$_cadf_gw" >> /etc/dhcp/dhclient.conf 2>/dev/null; then
                msg "${GREEN}  ✓ 已幂等写入 /etc/dhcp/dhclient.conf (supersede domain-name-servers # cubex-managed)${NC}"
                _cadf_changed=1
            else
                msg "${YELLOW}  ⚠️  无法写入 /etc/dhcp/dhclient.conf，请手动按指引配置。${NC}"
            fi
        fi
    fi

    if command -v nmcli >/dev/null 2>&1 && nmcli -t -f RUNNING general 2>/dev/null | grep -qi running; then
        _cadf_nm_updated=0
        for _cadf_nm_uuid in $(nmcli -t -f UUID connection show --active 2>/dev/null || true); do
            [ -z "$_cadf_nm_uuid" ] && continue
            _cadf_nm_cur=$(nmcli -g ipv4.dns connection show "$_cadf_nm_uuid" 2>/dev/null || true)
            _cadf_nm_ign=$(nmcli -g ipv4.ignore-auto-dns connection show "$_cadf_nm_uuid" 2>/dev/null || true)
            if [ "$_cadf_nm_ign" != "yes" ] || [ -z "$_cadf_nm_cur" ] || printf '%s\n' "$_cadf_nm_cur" | grep -Eq "(^|[,[:space:]])(127\.0\.0\.1|${LOCAL_IP})([,[:space:]]|$)"; then
                if nmcli connection modify "$_cadf_nm_uuid" ipv4.dns "${_cadf_gw},223.5.5.5" ipv4.ignore-auto-dns yes >/dev/null 2>&1; then
                    nmcli connection up "$_cadf_nm_uuid" >/dev/null 2>&1 || true
                    _cadf_nm_updated=1
                    _cadf_changed=1
                fi
            fi
        done
        if [ "$_cadf_nm_updated" -eq 1 ]; then
            msg "${GREEN}  ✓ 已通过 NetworkManager (nmcli) 固化活跃连接上游 DNS (${_cadf_gw}, 223.5.5.5)${NC}"
        fi
    fi

    if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet systemd-resolved 2>/dev/null; then
        if mkdir -p /etc/systemd/resolved.conf.d 2>/dev/null; then
            if {
                printf '# cubex-managed systemd-resolved anti-loop upstream\n'
                printf '[Resolve]\n'
                printf 'DNS=%s 223.5.5.5\n' "$_cadf_gw"
                printf 'FallbackDNS=119.29.29.29\n'
            } > /etc/systemd/resolved.conf.d/99-cubex.conf 2>/dev/null; then
                systemctl restart systemd-resolved >/dev/null 2>&1 || true
                msg "${GREEN}  ✓ 已幂等写入 /etc/systemd/resolved.conf.d/99-cubex.conf 并重载 systemd-resolved${NC}"
                _cadf_changed=1
            fi
        fi
    fi

    if [ -f /etc/resolv.conf ] && [ ! -L /etc/resolv.conf ]; then
        if [ -n "$RESOLV_LOOP_MATCHES" ] || [ "${CUBEX_FIX_DNS_EXPLICIT:-0}" = "1" ]; then
            _cadf_backup_once /etc/resolv.conf
            if {
                printf '# cubex-managed resolv.conf (do not use chattr +i)\n'
                printf 'nameserver %s\n' "$_cadf_gw"
                printf 'nameserver 223.5.5.5\n'
                printf 'nameserver 119.29.29.29\n'
            } > /etc/resolv.conf 2>/dev/null; then
                msg "${GREEN}  ✓ 已更新 /etc/resolv.conf 为独立上游 DNS (${_cadf_gw}, 223.5.5.5, 119.29.29.29)${NC}"
                _cadf_changed=1
            else
                msg "${YELLOW}  ⚠️  无法覆写 /etc/resolv.conf（可能为只读或符号链接），请检查权限或使用上述持久化方案。${NC}"
            fi
        fi
    fi

    [ "$_cadf_changed" -eq 1 ] && check_resolv_self_loop || true
}

cubex_verify_panel_alive() {
    _cvpa_host="${1:-127.0.0.1}"
    _cvpa_port="${2:-2026}"
    _cvpa_max="${3:-15}"
    _cvpa_exec_prefix="${4:-}"
    _cvpa_i=0
    while [ "$_cvpa_i" -lt "$_cvpa_max" ]; do
        if [ -z "$_cvpa_exec_prefix" ]; then
            if command -v curl >/dev/null 2>&1; then
                if curl -fsS -m 2 "http://127.0.0.1:${_cvpa_port}/api/health" >/dev/null 2>&1 || \
                   curl -fsS -m 2 "http://${_cvpa_host}:${_cvpa_port}/api/health" >/dev/null 2>&1; then
                    return 0
                fi
            elif command -v wget >/dev/null 2>&1; then
                if wget -q -T 2 -O - "http://127.0.0.1:${_cvpa_port}/api/health" >/dev/null 2>&1 || \
                   wget -q -T 2 -O - "http://${_cvpa_host}:${_cvpa_port}/api/health" >/dev/null 2>&1; then
                    return 0
                fi
            elif command -v nc >/dev/null 2>&1; then
                if nc -z -w 1 127.0.0.1 "$_cvpa_port" >/dev/null 2>&1; then
                    return 0
                fi
            fi
        else
            if [ "$_cvpa_host" != "127.0.0.1" ] && [ -n "$_cvpa_host" ]; then
                if command -v curl >/dev/null 2>&1 && curl -fsS -m 2 "http://${_cvpa_host}:${_cvpa_port}/api/health" >/dev/null 2>&1; then
                    return 0
                elif command -v wget >/dev/null 2>&1 && wget -q -T 2 -O - "http://${_cvpa_host}:${_cvpa_port}/api/health" >/dev/null 2>&1; then
                    return 0
                fi
            fi
            if $_cvpa_exec_prefix sh -c 'if command -v curl >/dev/null 2>&1; then curl -fsS -m 2 http://127.0.0.1:'"$_cvpa_port"'/api/health >/dev/null 2>&1; elif command -v wget >/dev/null 2>&1; then wget -q -T 2 -O - http://127.0.0.1:'"$_cvpa_port"'/api/health >/dev/null 2>&1; elif command -v nc >/dev/null 2>&1; then nc -z -w 1 127.0.0.1 '"$_cvpa_port"' >/dev/null 2>&1; else exit 1; fi' >/dev/null 2>&1; then
                return 0
            fi
        fi
        sleep 1
        _cvpa_i=$((_cvpa_i + 1))
    done
    return 1
}
