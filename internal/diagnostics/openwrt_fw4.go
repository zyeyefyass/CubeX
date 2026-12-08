package diagnostics

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

type openwrtFW4Deps struct {
	goos           string
	releaseFiles   []string
	hasUCIBin      func() bool
	isFW4Host      func(ctx context.Context) bool
	runUCICmd      func(ctx context.Context, args ...string) (string, error)
	reloadFirewall func(ctx context.Context) error
}

func defaultOpenWrtFW4Deps() openwrtFW4Deps {
	return openwrtFW4Deps{
		goos:         runtime.GOOS,
		releaseFiles: []string{"/etc/openwrt_release", "/etc/istoreos_version"},
		hasUCIBin: func() bool {
			_, err := exec.LookPath("uci")
			return err == nil
		},
		isFW4Host: func(ctx context.Context) bool {
			if _, err := exec.LookPath("fw4"); err == nil {
				return true
			}
			if raw, err := os.ReadFile("/etc/init.d/firewall"); err == nil {
				return strings.Contains(string(raw), "fw4")
			}
			return false
		},
		runUCICmd: func(ctx context.Context, args ...string) (string, error) {
			cCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			out, err := exec.CommandContext(cCtx, "uci", args...).CombinedOutput()
			return strings.TrimSpace(string(out)), err
		},
		reloadFirewall: func(ctx context.Context) error {
			cCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			return exec.CommandContext(cCtx, "/etc/init.d/firewall", "reload").Run()
		},
	}
}

var currentOpenWrtFW4Deps = defaultOpenWrtFW4Deps

func isOpenWrtHostEnv(deps openwrtFW4Deps) bool {
	if deps.goos != "linux" {
		return false
	}
	foundRelease := false
	for _, rf := range deps.releaseFiles {
		if _, err := os.Stat(rf); err == nil {
			foundRelease = true
			break
		}
	}
	if !foundRelease {
		return false
	}
	return deps.hasUCIBin != nil && deps.hasUCIBin()
}

// findOpenWrtLANZoneIndex 严格按 firewall.@zone[i].name == "lan" 精确定位 LAN 区域索引，绝不盲用 @zone[0]。
func findOpenWrtLANZoneIndex(ctx context.Context, deps openwrtFW4Deps) (idx int, forwardVal string, found bool) {
	for i := 0; i < 32; i++ {
		zoneSec := fmt.Sprintf("firewall.@zone[%d]", i)
		if _, err := deps.runUCICmd(ctx, "-q", "get", zoneSec); err != nil {
			break
		}
		name, _ := deps.runUCICmd(ctx, "-q", "get", zoneSec+".name")
		if strings.TrimSpace(name) == "lan" {
			fwd, _ := deps.runUCICmd(ctx, "-q", "get", zoneSec+".forward")
			return i, strings.TrimSpace(fwd), true
		}
	}
	return -1, "", false
}

func checkOpenWrtFW4ForwardWithDeps(ctx context.Context, deps openwrtFW4Deps) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "openwrt_fw4_forward",
		Title:    "OpenWrt / ImmortalWrt fw4 跨区转发与 Fake-IP 放行",
		Severity: "RECOMMENDED",
	}
	if !isOpenWrtHostEnv(deps) {
		item.Passed = true
		item.Detail = "非 OpenWrt / ImmortalWrt 宿主，无需调整 UCI fw4 区域转发策略"
		return item
	}

	var issues []string
	lanIdx, lanFwd, lanFound := findOpenWrtLANZoneIndex(ctx, deps)
	if lanFound && lanFwd != "ACCEPT" {
		issues = append(issues, fmt.Sprintf("firewall.@zone[%d](name=lan).forward=%q (应为 ACCEPT，否则可能把 Fake-IP 转发拒回无法连到端口)", lanIdx, lanFwd))
	}

	bypassTarget, _ := deps.runUCICmd(ctx, "-q", "get", "firewall.cubex_bypass.target")
	bypassDst, _ := deps.runUCICmd(ctx, "-q", "get", "firewall.cubex_bypass.dest_ip")
	if strings.TrimSpace(bypassTarget) != "ACCEPT" || strings.TrimSpace(bypassDst) != "198.18.0.0/15" {
		issues = append(issues, "缺少 firewall.cubex_bypass (198.18.0.0/15 ACCEPT) 放行规则")
	}

	if deps.isFW4Host != nil && deps.isFW4Host(ctx) {
		hairpinTarget, _ := deps.runUCICmd(ctx, "-q", "get", "firewall.cubex_fakeip_hairpin.target")
		if strings.TrimSpace(hairpinTarget) != "MASQUERADE" {
			issues = append(issues, "缺少 fw4 下的 firewall.cubex_fakeip_hairpin 对称回环规则")
		}
	}

	if len(issues) == 0 {
		item.Passed = true
		item.Detail = "OpenWrt LAN 区域转发与 198.18.0.0/15 fw4 放行规则均已正确就绪"
		return item
	}

	item.Passed = false
	item.Detail = strings.Join(issues, "；")
	item.Remediation = "请执行体检【一键代修】或按 lan 名称定位后设置 firewall.cubex_bypass (dest_ip=198.18.0.0/15, target=ACCEPT) 并执行 /etc/init.d/firewall reload"
	return item
}

func autoFixOpenWrtFW4ForwardWithDeps(ctx context.Context, deps openwrtFW4Deps, backupDir string, res DoctorAutoFixItemResult) DoctorAutoFixItemResult {
	if !isOpenWrtHostEnv(deps) {
		res.Status = "skipped"
		res.Message = "当前非 OpenWrt / ImmortalWrt 宿主机环境，跳过 fw4 UCI 修复。"
		return res
	}

	lanIdx, lanFwd, lanFound := findOpenWrtLANZoneIndex(ctx, deps)
	if lanFound {
		_ = os.MkdirAll(backupDir, 0700)
		ts := time.Now().Format("20060102-150405")
		bakFile := filepath.Join(backupDir, fmt.Sprintf("openwrt-lan-forward-%s.bak", ts))
		bakVal := lanFwd
		if bakVal == "" {
			bakVal = "__UNSET__"
		}
		if wErr := schema.WriteFileAtomicSecure(bakFile, []byte(fmt.Sprintf("zone_index=%d\nname=lan\nforward=%s\n", lanIdx, bakVal))); wErr == nil {
			res.BackupPath = bakFile
		}
		if lanFwd != "ACCEPT" {
			if out, err := deps.runUCICmd(ctx, "set", fmt.Sprintf("firewall.@zone[%d].forward=ACCEPT", lanIdx)); err != nil {
				res.Status = "failed"
				res.Message = fmt.Sprintf("写入 LAN 区域转发失败: %v (%s)", err, out)
				return res
			}
		}
	}

	cmds := [][]string{
		{"-q", "delete", "firewall.cubex_bypass"},
		{"set", "firewall.cubex_bypass=rule"},
		{"set", "firewall.cubex_bypass.name=CubeX-Bypass-Forward"},
		{"set", "firewall.cubex_bypass.src=*"},
		{"set", "firewall.cubex_bypass.dest=*"},
		{"set", "firewall.cubex_bypass.dest_ip=198.18.0.0/15"},
		{"set", "firewall.cubex_bypass.proto=all"},
		{"set", "firewall.cubex_bypass.target=ACCEPT"},
	}
	if deps.isFW4Host != nil && deps.isFW4Host(ctx) {
		cmds = append(cmds,
			[]string{"set", "firewall.cubex_bypass.no_flow_offload=1"},
			[]string{"-q", "delete", "firewall.cubex_fakeip_hairpin"},
			[]string{"set", "firewall.cubex_fakeip_hairpin=nat"},
			[]string{"set", "firewall.cubex_fakeip_hairpin.name=CubeX-FakeIP-Hairpin"},
			[]string{"set", "firewall.cubex_fakeip_hairpin.src=lan"},
			[]string{"set", "firewall.cubex_fakeip_hairpin.dest_ip=198.18.0.0/15"},
			[]string{"set", "firewall.cubex_fakeip_hairpin.proto=all"},
			[]string{"set", "firewall.cubex_fakeip_hairpin.target=MASQUERADE"},
		)
	}
	for _, args := range cmds {
		if len(args) > 0 && args[0] == "-q" {
			_, _ = deps.runUCICmd(ctx, args...)
			continue
		}
		if out, err := deps.runUCICmd(ctx, args...); err != nil {
			res.Status = "failed"
			res.Message = fmt.Sprintf("配置 UCI fw4 放行失败 (%s): %v (%s)", strings.Join(args, " "), err, out)
			return res
		}
	}
	if out, err := deps.runUCICmd(ctx, "commit", "firewall"); err != nil {
		res.Status = "failed"
		res.Message = fmt.Sprintf("提交 firewall UCI 配置失败: %v (%s)", err, out)
		return res
	}
	if deps.reloadFirewall != nil {
		_ = deps.reloadFirewall(ctx)
	}

	res.Status = "fixed"
	if lanFound {
		res.Message = "已按 name='lan'（zone[" + strconv.Itoa(lanIdx) + "]）备份原转发策略并放行 198.18.0.0/15 fw4 转发与 Hairpin NAT。"
	} else {
		res.Message = "未匹配到 name='lan' 区域（安全拒绝盲改 @zone[0]），已幂等补齐 firewall.cubex_bypass 与 198.18.0.0/15 fw4 规则并重载防火墙。"
	}
	return res
}
