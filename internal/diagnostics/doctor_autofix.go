package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

// DoctorAutoFixWhitelist 仅纳入 5 项安全可幂等回滚的宿主机底层排障项，严禁盲杀 dnsmasq 或修改未知防火墙表
var DoctorAutoFixWhitelist = map[string]bool{
	"host_ip_forward":        true,
	"host_rp_filter":         true,
	"host_nat_masquerade":    true,
	"resolv_conf_loop_guard": true,
	"port_53_listener":       true,
	"openwrt_fw4_forward":    true,
}

// IsDoctorAutoFixAllowed 返回指定诊断项是否允许执行安全一键代修
func IsDoctorAutoFixAllowed(id string) bool {
	return DoctorAutoFixWhitelist[strings.TrimSpace(id)]
}

// DoctorAutoFixRequest 前端或 CLI 发起体检安全一键代修的请求体
type DoctorAutoFixRequest struct {
	CheckIDs []string `json:"check_ids,omitempty"`
}

// DoctorAutoFixItemResult 单项代修执行与复检对比结果
type DoctorAutoFixItemResult struct {
	ID             string   `json:"id"`
	Status         string   `json:"status"` // fixed | skipped | manual_required | rejected | failed
	Message        string   `json:"message"`
	BackupPath     string   `json:"backup_path,omitempty"`
	ManualCommands []string `json:"manual_commands,omitempty"`
	BeforePassed   bool     `json:"before_passed"`
	AfterPassed    bool     `json:"after_passed"`
}

// DoctorAutoFixReport 一键代修汇总与自动三灯复检闭环报告
type DoctorAutoFixReport struct {
	OK                      bool                      `json:"ok"`
	FixedCount              int                       `json:"fixed_count"`
	BackupDir               string                    `json:"backup_dir"`
	Results                 []DoctorAutoFixItemResult `json:"results"`
	TransparentForwardAfter TransparentForwardStatus  `json:"transparent_forward_after"`
	DoctorAfter             *DoctorCardReport         `json:"doctor_after,omitempty"`
}

type autoFixDeps struct {
	goos              string
	sysctlConfPath    string
	ipForwardProcPath string
	rpFilterProcDir   string
	resolvConfPath    string
	dhcpcdConfPath    string
	dhclientConfPath  string
	resolvedDropIn    string
	resolvedDNSDropIn string
	systemdResolvReal string
	nmcliBin          string
	runCmd            func(ctx context.Context, name string, args ...string) (string, error)
	listPort53        func(ctx context.Context) (string, error)
	listNatRules      func(ctx context.Context) (string, error)
	detectDefaultGw   func() (gw string, iface string)
}

func defaultAutoFixDeps() autoFixDeps {
	return autoFixDeps{
		goos:              runtime.GOOS,
		sysctlConfPath:    "/etc/sysctl.d/99-cubex.conf",
		ipForwardProcPath: "/proc/sys/net/ipv4/ip_forward",
		rpFilterProcDir:   "/proc/sys/net/ipv4/conf",
		resolvConfPath:    "/etc/resolv.conf",
		dhcpcdConfPath:    "/etc/dhcpcd.conf",
		dhclientConfPath:  "/etc/dhcp/dhclient.conf",
		resolvedDropIn:    "/etc/systemd/resolved.conf.d/99-cubex.conf",
		resolvedDNSDropIn: "/etc/systemd/resolved.conf.d/99-cubex-dns.conf",
		systemdResolvReal: "/run/systemd/resolve/resolv.conf",
		nmcliBin:          "nmcli",
		runCmd: func(ctx context.Context, name string, args ...string) (string, error) {
			cCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			out, err := exec.CommandContext(cCtx, name, args...).CombinedOutput()
			return string(out), err
		},
		listPort53:   listPort53Func,
		listNatRules: listNatPostroutingFunc,
		detectDefaultGw: func() (string, string) {
			topo := netenv.DetectHostTopology("", "")
			return strings.TrimSpace(topo.GatewayIP), strings.TrimSpace(topo.Interface)
		},
	}
}

// RunDoctorAutoFix 对白名单诊断项执行带备份的安全代修，并在修复后自动复检三灯与全量诊断卡
func RunDoctorAutoFix(ctx context.Context, hostIP string, controlPort int, workDir string, req DoctorAutoFixRequest) *DoctorAutoFixReport {
	if ctx == nil {
		ctx = context.Background()
	}
	deps := defaultAutoFixDeps()
	layout := config.ResolveStorageLayout(workDir)
	backupDir := filepath.Join(layout.DataDir, "backups", "doctor")

	beforeDoc := RunDoctorCardWithWorkDir(ctx, hostIP, controlPort, "198.18.0.0/15", workDir)
	beforeMap := make(map[string]CheckItemStatus, len(beforeDoc.Checks))
	for _, c := range beforeDoc.Checks {
		beforeMap[c.ID] = c
	}

	targets := req.CheckIDs
	if len(targets) == 0 {
		// 未指定时自动修复当前未通过的全部白名单项
		for _, c := range beforeDoc.Checks {
			if !c.Passed && IsDoctorAutoFixAllowed(c.ID) {
				targets = append(targets, c.ID)
			}
		}
	}

	report := &DoctorAutoFixReport{
		OK:        true,
		BackupDir: backupDir,
		Results:   make([]DoctorAutoFixItemResult, 0, len(targets)),
	}

	for _, rawID := range targets {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		before := beforeMap[id]
		if !IsDoctorAutoFixAllowed(id) {
			report.Results = append(report.Results, DoctorAutoFixItemResult{
				ID:           id,
				Status:       "rejected",
				Message:      "该诊断项不在安全自动代修白名单内，为防误操作已拒绝自动改动，请按指引人工核对处理。",
				BeforePassed: before.Passed,
				AfterPassed:  before.Passed,
			})
			report.OK = false
			continue
		}
		res := executeAutoFixItem(ctx, deps, id, hostIP, backupDir, before)
		if res.Status == "fixed" {
			report.FixedCount++
		} else if res.Status == "failed" {
			report.OK = false
		}
		report.Results = append(report.Results, res)
	}

	// 修复后自动连跑三灯复检与体检卡闭环验证
	report.TransparentForwardAfter = CheckTransparentForwarding(ctx)
	afterDoc := RunDoctorCardWithWorkDir(ctx, hostIP, controlPort, "198.18.0.0/15", workDir)
	afterMap := make(map[string]CheckItemStatus, len(afterDoc.Checks))
	for _, c := range afterDoc.Checks {
		afterMap[c.ID] = c
	}
	for i := range report.Results {
		if after, ok := afterMap[report.Results[i].ID]; ok {
			report.Results[i].AfterPassed = after.Passed
		}
	}
	report.DoctorAfter = afterDoc.DesensitizedCopy()
	return report
}

func isPermissionOrReadOnlyErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "read-only file system") ||
		strings.Contains(msg, "operation not permitted") ||
		strings.Contains(msg, "erofs") ||
		strings.Contains(msg, "eacces")
}

func backupFileIfPresent(srcPath, backupDir, label string) string {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return ""
	}
	_ = os.MkdirAll(backupDir, 0700)
	ts := time.Now().Format("20060102-150405")
	dest := filepath.Join(backupDir, fmt.Sprintf("%s-%s.bak", label, ts))
	if wErr := schema.WriteFileAtomicSecure(dest, data); wErr == nil {
		return dest
	}
	return ""
}

func upsertSysctlKeys(confPath, backupDir string, kvs map[string]string) (string, error) {
	backup := backupFileIfPresent(confPath, backupDir, "99-cubex-sysctl")
	var lines []string
	if raw, err := os.ReadFile(confPath); err == nil {
		lines = strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	}
	seen := make(map[string]bool, len(kvs))
	out := make([]string, 0, len(lines)+len(kvs)+2)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		matchedKey := ""
		for k := range kvs {
			if strings.HasPrefix(trimmed, k+"=") || strings.HasPrefix(trimmed, k+" ") {
				matchedKey = k
				break
			}
		}
		if matchedKey != "" {
			if !seen[matchedKey] {
				out = append(out, fmt.Sprintf("%s = %s", matchedKey, kvs[matchedKey]))
				seen[matchedKey] = true
			}
			continue
		}
		out = append(out, line)
	}
	if len(out) == 0 || !strings.Contains(out[0], "cubex-managed") {
		out = append([]string{"# cubex-managed sysctl settings"}, out...)
	}
	for k, v := range kvs {
		if !seen[k] {
			out = append(out, fmt.Sprintf("%s = %s", k, v))
		}
	}
	content := strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(confPath), 0755); err != nil {
		return backup, err
	}
	if err := config.WriteFileAtomic(confPath, []byte(content), 0644); err != nil {
		return backup, err
	}
	return backup, nil
}

func executeAutoFixItem(ctx context.Context, deps autoFixDeps, id, hostIP, backupDir string, before CheckItemStatus) DoctorAutoFixItemResult {
	res := DoctorAutoFixItemResult{
		ID:           id,
		BeforePassed: before.Passed,
	}
	if deps.goos != "linux" {
		res.Status = "manual_required"
		res.Message = "当前运行在非 Linux 环境，自动代修仅在 Linux 宿主机/容器内生效。"
		if before.Remediation != "" {
			res.ManualCommands = []string{before.Remediation}
		}
		return res
	}

	switch id {
	case "host_ip_forward":
		return autoFixIPForward(ctx, deps, backupDir, res)
	case "host_rp_filter":
		return autoFixRPFilter(ctx, deps, backupDir, res)
	case "host_nat_masquerade":
		return autoFixNatMasquerade(ctx, deps, backupDir, res)
	case "resolv_conf_loop_guard":
		return autoFixResolvLoop(ctx, deps, hostIP, backupDir, res)
	case "port_53_listener":
		return autoFixPort53Listener(ctx, deps, hostIP, backupDir, res)
	case "openwrt_fw4_forward":
		return autoFixOpenWrtFW4ForwardWithDeps(ctx, currentOpenWrtFW4Deps(), backupDir, res)
	default:
		res.Status = "rejected"
		res.Message = "不在白名单内"
		return res
	}
}

func autoFixIPForward(ctx context.Context, deps autoFixDeps, backupDir string, res DoctorAutoFixItemResult) DoctorAutoFixItemResult {
	manual := []string{
		"sysctl -w net.ipv4.ip_forward=1",
		"echo 'net.ipv4.ip_forward = 1' | tee -a /etc/sysctl.d/99-cubex.conf && sysctl --system",
	}
	if err := os.WriteFile(deps.ipForwardProcPath, []byte("1\n"), 0644); err != nil {
		if _, cErr := deps.runCmd(ctx, "sysctl", "-w", "net.ipv4.ip_forward=1"); cErr != nil {
			res.Status = "manual_required"
			res.Message = fmt.Sprintf("无权直接写入内核转发开关（只读容器或缺少特权：%v），请在宿主机手动执行以下命令：", err)
			res.ManualCommands = manual
			return res
		}
	}
	backup, pErr := upsertSysctlKeys(deps.sysctlConfPath, backupDir, map[string]string{
		"net.ipv4.ip_forward": "1",
	})
	res.BackupPath = backup
	if pErr != nil {
		if isPermissionOrReadOnlyErr(pErr) {
			res.Status = "fixed"
			res.Message = "已即时开启内核 IPv4 转发，但 /etc/sysctl.d 只读无法持久化，重启后需在宿主机配置。"
			res.ManualCommands = manual[1:]
			return res
		}
		res.Status = "fixed"
		res.Message = fmt.Sprintf("已即时开启 IPv4 转发（持久化写入提示：%v）", pErr)
		return res
	}
	res.Status = "fixed"
	res.Message = "已开启 IPv4 转发并幂等持久化至 /etc/sysctl.d/99-cubex.conf。"
	return res
}

func autoFixRPFilter(ctx context.Context, deps autoFixDeps, backupDir string, res DoctorAutoFixItemResult) DoctorAutoFixItemResult {
	_, iface := deps.detectDefaultGw()
	targets := []string{"all", "default"}
	if iface != "" && iface != "all" && iface != "default" && !strings.ContainsAny(iface, "/ \t\n") {
		targets = append(targets, iface)
	}
	manual := []string{
		"sysctl -w net.ipv4.conf.all.rp_filter=2 net.ipv4.conf.default.rp_filter=2",
	}
	if iface != "" {
		manual = append(manual, fmt.Sprintf("sysctl -w net.ipv4.conf.%s.rp_filter=2", iface))
	}

	kvs := make(map[string]string, len(targets))
	applied := 0
	var lastErr error
	for _, name := range targets {
		p := filepath.Join(deps.rpFilterProcDir, name, "rp_filter")
		key := fmt.Sprintf("net.ipv4.conf.%s.rp_filter", name)
		kvs[key] = "2"
		if err := os.WriteFile(p, []byte("2\n"), 0644); err != nil {
			if _, cErr := deps.runCmd(ctx, "sysctl", "-w", key+"=2"); cErr != nil {
				lastErr = err
				continue
			}
		}
		applied++
	}
	if applied == 0 {
		res.Status = "manual_required"
		res.Message = fmt.Sprintf("当前容器无权修改反向路径校验参数（%v），请在宿主机执行：", lastErr)
		res.ManualCommands = manual
		return res
	}
	backup, pErr := upsertSysctlKeys(deps.sysctlConfPath, backupDir, kvs)
	res.BackupPath = backup
	if pErr != nil {
		res.Status = "fixed"
		res.Message = fmt.Sprintf("已将反向路径校验调整为宽松模式 (rp_filter=2)，持久化文件写入受限：%v", pErr)
		res.ManualCommands = manual
		return res
	}
	res.Status = "fixed"
	res.Message = fmt.Sprintf("已将 %s 的 rp_filter 设为宽松模式 (2) 并写入 /etc/sysctl.d/99-cubex.conf。", strings.Join(targets, "/"))
	return res
}

func autoFixNatMasquerade(ctx context.Context, deps autoFixDeps, backupDir string, res DoctorAutoFixItemResult) DoctorAutoFixItemResult {
	out, err := deps.listNatRules(ctx)
	if err != nil {
		res.Status = "manual_required"
		res.Message = "无法读取宿主机 iptables nat 规则表，请在宿主机检查并清理无条件全局 MASQUERADE。"
		res.ManualCommands = []string{"iptables -t nat -D POSTROUTING -j MASQUERADE"}
		return res
	}
	conflicts := findUnconditionalGlobalMasqueradeRules(out)
	if len(conflicts) == 0 {
		res.Status = "skipped"
		res.Message = "当前未发现无条件全局 MASQUERADE 冲突规则，无需修改。"
		return res
	}

	// 变更前先备份 iptables nat 表快照
	if rawSave, sErr := deps.runCmd(ctx, "iptables-save", "-t", "nat"); sErr == nil && strings.TrimSpace(rawSave) != "" {
		_ = os.MkdirAll(backupDir, 0700)
		dest := filepath.Join(backupDir, fmt.Sprintf("iptables-nat-%s.rules", time.Now().Format("20060102-150405")))
		if schema.WriteFileAtomicSecure(dest, []byte(rawSave)) == nil {
			res.BackupPath = dest
		}
	}

	removed := 0
	var manual []string
	for _, ruleLine := range conflicts {
		tokens := splitIptablesArgs(ruleLine)
		if len(tokens) < 4 || tokens[0] != "-A" {
			continue
		}
		delArgs := append([]string{"-t", "nat", "-D"}, tokens[1:]...)
		if _, dErr := deps.runCmd(ctx, "iptables", delArgs...); dErr != nil {
			manual = append(manual, "iptables "+strings.Join(delArgs, " "))
			continue
		}
		removed++
	}
	if removed == 0 {
		res.Status = "manual_required"
		res.Message = "缺少 NET_ADMIN 权限无法自动删除无条件全局 NAT 伪装规则，请在宿主机执行："
		res.ManualCommands = manual
		return res
	}
	res.Status = "fixed"
	res.Message = fmt.Sprintf("已精准移除 %d 条无条件全局 MASQUERADE 规则（已保留所有按出站口/子网限定的合法 NAT 规则）。", removed)
	return res
}

func backupSiblingOnceIfPresent(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	bakPath := path + ".cubex.bak"
	if _, err := os.Stat(bakPath); err == nil {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = config.WriteFileAtomic(bakPath, raw, 0644)
}

func autoFixResolvLoop(ctx context.Context, deps autoFixDeps, hostIP, backupDir string, res DoctorAutoFixItemResult) DoctorAutoFixItemResult {
	gw, _ := deps.detectDefaultGw()
	safeGW := gw
	if safeGW == "" || safeGW == hostIP || strings.HasPrefix(safeGW, "127.") {
		safeGW = "223.5.5.5"
	}

	backupResolv := backupFileIfPresent(deps.resolvConfPath, backupDir, "resolv.conf")
	backupSiblingOnceIfPresent(deps.resolvConfPath)
	res.BackupPath = backupResolv

	var fixedStacks []string

	// 1. dhcpcd 栈：追加 nohook resolv.conf
	if raw, err := os.ReadFile(deps.dhcpcdConfPath); err == nil {
		text := string(raw)
		if !strings.Contains(text, "# cubex-managed") && !strings.Contains(text, "nohook resolv.conf") {
			_ = backupFileIfPresent(deps.dhcpcdConfPath, backupDir, "dhcpcd.conf")
			backupSiblingOnceIfPresent(deps.dhcpcdConfPath)
			updated := strings.TrimRight(text, "\n") + "\n\n# cubex-managed-next\nnohook resolv.conf\n"
			if wErr := config.WriteFileAtomic(deps.dhcpcdConfPath, []byte(updated), 0644); wErr == nil {
				_, _ = deps.runCmd(ctx, "systemctl", "reload-or-restart", "dhcpcd")
				fixedStacks = append(fixedStacks, "dhcpcd")
			}
		}
	}

	// 2. dhclient 栈（仅在配置文件或 dhclient 二进制+配置目录实际存在时处理，绝不在无 dhclient 的最小化 Debian 上盲写报错）
	dhclientDirExists := false
	if st, err := os.Stat(filepath.Dir(deps.dhclientConfPath)); err == nil && st.IsDir() {
		dhclientDirExists = true
	}
	_, hasDhclientBin := findHostBinary("dhclient")
	if raw, err := os.ReadFile(deps.dhclientConfPath); err == nil {
		text := string(raw)
		if !strings.Contains(text, "# cubex-managed") && !strings.Contains(text, "supersede domain-name-servers") {
			_ = backupFileIfPresent(deps.dhclientConfPath, backupDir, "dhclient.conf")
			backupSiblingOnceIfPresent(deps.dhclientConfPath)
			updated := strings.TrimRight(text, "\n") + fmt.Sprintf("\n\n# cubex-managed-next\nsupersede domain-name-servers %s, 223.5.5.5;\n", safeGW)
			if wErr := config.WriteFileAtomic(deps.dhclientConfPath, []byte(updated), 0644); wErr == nil {
				fixedStacks = append(fixedStacks, "dhclient")
			}
		}
	} else if os.IsNotExist(err) && hasDhclientBin && dhclientDirExists {
		line := fmt.Sprintf("# cubex-managed-next\nsupersede domain-name-servers %s, 223.5.5.5;\n", safeGW)
		if wErr := config.WriteFileAtomic(deps.dhclientConfPath, []byte(line), 0644); wErr == nil {
			fixedStacks = append(fixedStacks, "dhclient")
		}
	}

	// 3. systemd-resolved 栈（仅当服务活跃时写入独立 DNS drop-in）
	if deps.resolvedDNSDropIn != "" {
		if _, err := deps.runCmd(ctx, "systemctl", "is-active", "--quiet", "systemd-resolved"); err == nil {
			if os.MkdirAll(filepath.Dir(deps.resolvedDNSDropIn), 0755) == nil {
				_ = backupFileIfPresent(deps.resolvedDNSDropIn, backupDir, "99-cubex-dns")
				content := fmt.Sprintf("# cubex-managed systemd-resolved anti-loop upstream\n[Resolve]\nDNS=%s 223.5.5.5\nFallbackDNS=119.29.29.29\n", safeGW)
				if wErr := config.WriteFileAtomic(deps.resolvedDNSDropIn, []byte(content), 0644); wErr == nil {
					_, _ = deps.runCmd(ctx, "systemctl", "restart", "systemd-resolved")
					fixedStacks = append(fixedStacks, "systemd-resolved")
				}
			}
		}
	}

	// 4. NetworkManager 栈（存在活跃连接时锁定独立上游并开启 ignore-auto-dns）
	if nmOut, err := deps.runCmd(ctx, "systemctl", "is-active", "--quiet", "NetworkManager"); err == nil {
		_ = nmOut
		if activeRaw, aErr := deps.runCmd(ctx, deps.nmcliBin, "-t", "-f", "NAME,TYPE", "connection", "show", "--active"); aErr == nil {
			for _, line := range strings.Split(strings.TrimSpace(activeRaw), "\n") {
				parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
				if len(parts) != 2 {
					continue
				}
				connName, connType := strings.TrimSpace(parts[0]), strings.ToLower(strings.TrimSpace(parts[1]))
				if connName == "" || strings.Contains(connType, "loopback") || strings.Contains(connType, "tun") || strings.Contains(connType, "bridge") {
					continue
				}
				if _, mErr := deps.runCmd(ctx, deps.nmcliBin, "con", "mod", connName, "ipv4.dns", safeGW+" 223.5.5.5", "ipv4.ignore-auto-dns", "yes"); mErr == nil {
					_, _ = deps.runCmd(ctx, deps.nmcliBin, "con", "up", connName)
					fixedStacks = append(fixedStacks, "NetworkManager("+connName+")")
				}
			}
		}
	}

	// 5. 非符号链接 /etc/resolv.conf 写入安全独立上游（绝不使用 chattr +i）
	if info, lErr := os.Lstat(deps.resolvConfPath); lErr == nil && (info.Mode()&os.ModeSymlink) != 0 {
		if len(fixedStacks) > 0 {
			res.Status = "fixed"
			res.Message = fmt.Sprintf("已加固 %s 防 DNS 自环（上游 %s / 223.5.5.5 / 119.29.29.29），/etc/resolv.conf 为托管符号链接保持完整。", strings.Join(fixedStacks, ", "), safeGW)
			return res
		}
	}

	var sb strings.Builder
	sb.WriteString("# cubex-managed resolv.conf (do not use chattr +i)\n")
	if safeGW != "223.5.5.5" {
		sb.WriteString("nameserver " + safeGW + "\n")
	}
	sb.WriteString("nameserver 223.5.5.5\n")
	sb.WriteString("nameserver 119.29.29.29\n")

	if err := config.WriteFileAtomic(deps.resolvConfPath, []byte(sb.String()), 0644); err != nil {
		if len(fixedStacks) > 0 {
			res.Status = "fixed"
			res.Message = fmt.Sprintf("已加固 %s 防覆盖配置，但 /etc/resolv.conf 只读（%v），可按需在宿主机核对。", strings.Join(fixedStacks, ", "), err)
			return res
		}
		res.Status = "manual_required"
		res.Message = fmt.Sprintf("无法写入 /etc/resolv.conf（只读挂载或权限不足：%v），请在宿主机手动执行：", err)
		res.ManualCommands = []string{
			fmt.Sprintf("printf '# cubex-managed\\nnameserver %s\\nnameserver 223.5.5.5\\nnameserver 119.29.29.29\\n' > /etc/resolv.conf", safeGW),
		}
		return res
	}
	res.Status = "fixed"
	if len(fixedStacks) > 0 {
		res.Message = fmt.Sprintf("已将宿主机 /etc/resolv.conf 与 %s 修复加固为独立上游（%s / 223.5.5.5 / 119.29.29.29）。", strings.Join(fixedStacks, ", "), safeGW)
	} else {
		res.Message = fmt.Sprintf("已将宿主机 /etc/resolv.conf 修复为安全独立上游（%s / 223.5.5.5 / 119.29.29.29）。", safeGW)
	}
	return res
}

// AutoRemediateResolvSelfLoopIfNeeded 在运行时/启动期检测到宿主机真实 DNS 自环时自动安全修复（带 .cubex.bak 备份，绝不使用 chattr +i）。
func AutoRemediateResolvSelfLoopIfNeeded(ctx context.Context, hostIP, workDir string) *DoctorAutoFixItemResult {
	if runtime.GOOS != "linux" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	deps := defaultAutoFixDeps()
	layout := config.ResolveStorageLayout(workDir)
	backupDir := filepath.Join(layout.DataDir, "backups", "doctor")
	res := autoFixResolvLoop(ctx, deps, hostIP, backupDir, DoctorAutoFixItemResult{
		ID:           "resolv_conf_loop_guard",
		BeforePassed: false,
	})
	return &res
}

func hasNonLoopbackNameserver(raw, hostIP string) bool {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && fields[0] == "nameserver" {
			ns := strings.TrimSpace(fields[1])
			if ns == "" || strings.HasPrefix(ns, "127.") || ns == "::1" || (hostIP != "" && ns == hostIP) {
				continue
			}
			return true
		}
	}
	return false
}

func autoFixPort53Listener(ctx context.Context, deps autoFixDeps, hostIP, backupDir string, res DoctorAutoFixItemResult) DoctorAutoFixItemResult {
	out, err := deps.listPort53(ctx)
	if err != nil {
		res.Status = "manual_required"
		res.Message = "无法查询宿主机 :53 端口占用状态，请手动检查。"
		res.ManualCommands = []string{"ss -lntup 'sport = :53' || netstat -lntup | grep ':53 '"}
		return res
	}

	hasSystemdResolved := false
	var otherBlockers []string
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, ":53 ") && !strings.Contains(line, ":53\t") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "mihomo") || strings.Contains(lower, "sing-box") || strings.Contains(lower, "cubexd") {
			continue
		}
		if strings.Contains(lower, "systemd-resolve") {
			hasSystemdResolved = true
			continue
		}
		otherBlockers = append(otherBlockers, strings.TrimSpace(line))
	}

	if len(otherBlockers) > 0 {
		res.Status = "manual_required"
		res.Message = "检测到 :53 端口被非 systemd-resolved 服务（如 dnsmasq 或其他自建 DNS）占用，安全策略拒绝盲目终止进程，请按需人工调整。"
		res.ManualCommands = []string{
			"ss -lntup 'sport = :53'",
			"# 若为主路由 dnsmasq，请在 /etc/dnsmasq.conf 设置 port=0 或为 CubeX 使用独立容器 IP",
		}
		return res
	}
	if !hasSystemdResolved {
		res.Status = "skipped"
		res.Message = "未检测到 systemd-resolved 占坑 :53 端口，无需操作。"
		return res
	}

	// 1. 备份当前 /etc/resolv.conf（保留软链目标或原文件内容）与现有 drop-in
	resolvWasSymlink := false
	resolvOrigLink := ""
	var resolvOrigContent []byte
	if target, lErr := os.Readlink(deps.resolvConfPath); lErr == nil {
		resolvWasSymlink = true
		resolvOrigLink = target
	} else if raw, rErr := os.ReadFile(deps.resolvConfPath); rErr == nil {
		resolvOrigContent = raw
	}
	dropInExisted := false
	var dropInOrigContent []byte
	if raw, rErr := os.ReadFile(deps.resolvedDropIn); rErr == nil {
		dropInExisted = true
		dropInOrigContent = raw
	}
	res.BackupPath = backupFileIfPresent(deps.resolvConfPath, backupDir, "resolv.conf-before-resolved")
	_ = backupFileIfPresent(deps.resolvedDropIn, backupDir, "99-cubex-resolved")

	rollbackResolved := func() {
		if dropInExisted {
			_ = config.WriteFileAtomic(deps.resolvedDropIn, dropInOrigContent, 0644)
		} else {
			_ = os.Remove(deps.resolvedDropIn)
		}
		if resolvWasSymlink && resolvOrigLink != "" {
			_ = os.Remove(deps.resolvConfPath)
			_ = os.Symlink(resolvOrigLink, deps.resolvConfPath)
		} else if len(resolvOrigContent) > 0 {
			_ = os.Remove(deps.resolvConfPath)
			_ = config.WriteFileAtomic(deps.resolvConfPath, resolvOrigContent, 0644)
		}
	}

	// 2. 独立写入 /etc/systemd/resolved.conf.d/99-cubex.conf，不修改系统原文件，uninstall --purge 同步清理
	dropInContent := "# cubex-managed: disable systemd-resolved local stub on 127.0.0.53:53\n[Resolve]\nDNSStubListener=no\n"
	if err := os.MkdirAll(filepath.Dir(deps.resolvedDropIn), 0755); err != nil {
		res.Status = "manual_required"
		res.Message = fmt.Sprintf("无法创建 /etc/systemd/resolved.conf.d（只读或无权限：%v），请在宿主机执行：", err)
		res.ManualCommands = []string{
			"mkdir -p /etc/systemd/resolved.conf.d && printf '[Resolve]\\nDNSStubListener=no\\n' > /etc/systemd/resolved.conf.d/99-cubex.conf",
			"ln -sf /run/systemd/resolve/resolv.conf /etc/resolv.conf && systemctl restart systemd-resolved",
		}
		return res
	}
	if err := config.WriteFileAtomic(deps.resolvedDropIn, []byte(dropInContent), 0644); err != nil {
		res.Status = "manual_required"
		res.Message = fmt.Sprintf("写入 %s 失败（%v），请手动执行：", deps.resolvedDropIn, err)
		res.ManualCommands = []string{
			"printf '[Resolve]\\nDNSStubListener=no\\n' > /etc/systemd/resolved.conf.d/99-cubex.conf && systemctl restart systemd-resolved",
		}
		return res
	}

	// 3. 防宿主机断网关键保护：如果 /etc/resolv.conf 指向 127.0.0.53 或 stub-resolv.conf，同步切换至真实上游
	needSwitchResolv := false
	if linkTarget, lErr := os.Readlink(deps.resolvConfPath); lErr == nil && strings.Contains(linkTarget, "stub-resolv.conf") {
		needSwitchResolv = true
	} else if curRaw, rErr := os.ReadFile(deps.resolvConfPath); rErr == nil {
		if strings.Contains(string(curRaw), "127.0.0.53") && !hasNonLoopbackNameserver(string(curRaw), hostIP) {
			needSwitchResolv = true
		}
	}

	if needSwitchResolv {
		switchedToReal := false
		if realRaw, rErr := os.ReadFile(deps.systemdResolvReal); rErr == nil && hasNonLoopbackNameserver(string(realRaw), hostIP) {
			_ = os.Remove(deps.resolvConfPath)
			if sErr := os.Symlink(deps.systemdResolvReal, deps.resolvConfPath); sErr == nil {
				switchedToReal = true
			}
		}
		if !switchedToReal {
			gw, _ := deps.detectDefaultGw()
			var sb strings.Builder
			sb.WriteString("# cubex-managed resolv.conf (fallback after disabling systemd-resolved stub)\n")
			if gw != "" && gw != hostIP && !strings.HasPrefix(gw, "127.") {
				sb.WriteString("nameserver " + gw + "\n")
			}
			sb.WriteString("nameserver 223.5.5.5\nnameserver 119.29.29.29\n")
			_ = os.Remove(deps.resolvConfPath)
			_ = config.WriteFileAtomic(deps.resolvConfPath, []byte(sb.String()), 0644)
		}
	}

	// 4. 重载 systemd-resolved 释放 127.0.0.53:53；失败则立即自动回滚原配置防断网
	if _, rErr := deps.runCmd(ctx, "systemctl", "restart", "systemd-resolved"); rErr != nil {
		rollbackResolved()
		res.Status = "manual_required"
		res.Message = fmt.Sprintf("重启 systemd-resolved 失败（%v），已自动回滚 %s 与 %s 原状态以防断网，请在宿主机手动检查后执行：systemctl restart systemd-resolved", rErr, deps.resolvedDropIn, deps.resolvConfPath)
		res.ManualCommands = []string{"systemctl restart systemd-resolved"}
		return res
	}

	res.Status = "fixed"
	res.Message = "已写入 /etc/systemd/resolved.conf.d/99-cubex.conf 关闭本地 53 端口占坑，安全切换 /etc/resolv.conf 上游并重启 systemd-resolved（宿主机 DNS 零中断）。"
	return res
}

// RestoreDoctorBackup restores a single backed-up configuration file safely (internal helper & tests).
func RestoreDoctorBackup(backupPath, targetPath string) error {
	if strings.TrimSpace(backupPath) == "" || strings.TrimSpace(targetPath) == "" {
		return fmt.Errorf("backupPath and targetPath are required")
	}
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		return fmt.Errorf("read backup failed: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
		return fmt.Errorf("ensure target dir failed: %w", err)
	}
	_ = os.Remove(targetPath)
	return config.WriteFileAtomic(targetPath, raw, 0644)
}
