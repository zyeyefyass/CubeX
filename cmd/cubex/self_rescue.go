package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

var (
	elfMagic            = []byte{0x7f, 'E', 'L', 'F'}
	reservedCorePortSet = map[int]string{
		53:   "DNS 服务端口",
		1053: "内核内置 DNS 端口",
		5353: "mDNS 服务端口",
		7890: "混合代理端口 (Mixed)",
		7891: "SOCKS 代理端口",
		7892: "透明代理端口 (TProxy)",
		7893: "重定向代理端口 (Redir)",
		9090: "Clash API 控制端口",
		9091: "备用控制端口",
	}
	initListenPortRe = regexp.MustCompile(`(?m)^LISTEN_PORT="?[0-9]+"?`)
	luciPortRe       = regexp.MustCompile(`(window\.location\.hostname \+ ':)[0-9]+(/')`)
	luciDescPortRe   = regexp.MustCompile(`(dedicated port :|Console \(:)[0-9]+`)
)

func resolveOfflineWorkDir(explicitDir string) string {
	if strings.TrimSpace(explicitDir) != "" {
		return filepath.Clean(explicitDir)
	}
	if envDir := strings.TrimSpace(os.Getenv("CUBEX_WORKDIR")); envDir != "" {
		return filepath.Clean(envDir)
	}
	return config.ResolveDefaultWorkDir()
}

func resolveOfflineDataDir(explicitDir string) string {
	wd := resolveOfflineWorkDir(explicitDir)
	return config.ResolveStorageLayout(wd).DataDir
}

func parseFlagDir(args []string) (string, []string) {
	var dir string
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--dir" && i+1 < len(args) {
			dir = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(args[i], "--dir=") {
			dir = strings.TrimPrefix(args[i], "--dir=")
			continue
		}
		rest = append(rest, args[i])
	}
	return dir, rest
}

func resolveCubexdBinaryPath(explicitBin string) string {
	if strings.TrimSpace(explicitBin) != "" {
		return filepath.Clean(explicitBin)
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "cubexd"))
	}
	candidates = append(candidates,
		"/opt/cubex/bin/cubexd",
		"/app/bin/cubexd",
		"/opt/CubeX/bin/cubexd",
		filepath.Join(config.ResolveDefaultWorkDir(), "bin", "cubexd"),
		"cubexd",
	)
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
		if st, err := os.Stat(c + ".bak"); err == nil && !st.IsDir() {
			return c
		}
	}
	return candidates[0]
}

func verifyELFFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.IsDir() || st.Size() == 0 {
		return fmt.Errorf("备份文件为空或不是普通文件: %s", path)
	}
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return fmt.Errorf("读取备份文件头失败: %w", err)
	}
	if !bytes.Equal(hdr, elfMagic) {
		return fmt.Errorf("备份文件不是合法的 ELF 可执行文件 (magic=%x)", hdr)
	}
	return nil
}

func smokeTestBinary(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-help")
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("备份程序 -help 冒烟检查超时 (>5s)")
	}
	text := string(out)
	if strings.Contains(text, "-listen") || strings.Contains(text, "-dir") || strings.Contains(text, "Usage of") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("备份程序 -help 冒烟检查失败: %v (%s)", err, strings.TrimSpace(text))
	}
	return nil
}

type rollbackOptions struct {
	BinPath   string
	CheckELF  bool
	SmokeTest func(path string) error
}

func performRollback(opts rollbackOptions) (string, error) {
	binPath := opts.BinPath
	bakPath := binPath + ".bak"

	st, err := os.Stat(bakPath)
	if err != nil {
		return "", fmt.Errorf("未找到可用回滚快照 %s: %w", bakPath, err)
	}
	if st.IsDir() || st.Size() == 0 {
		return "", fmt.Errorf("回滚快照 %s 为空或不是普通文件", bakPath)
	}
	if opts.CheckELF {
		if err := verifyELFFile(bakPath); err != nil {
			return "", err
		}
	}
	if opts.SmokeTest != nil {
		if err := opts.SmokeTest(bakPath); err != nil {
			return "", err
		}
	}

	tmpCur := binPath + ".rollback_tmp"
	_ = os.Remove(tmpCur)

	hadCur := false
	if _, err := os.Stat(binPath); err == nil {
		if err := os.Rename(binPath, tmpCur); err != nil {
			return "", fmt.Errorf("暂存当前程序失败: %w", err)
		}
		hadCur = true
	}

	if err := os.Rename(bakPath, binPath); err != nil {
		if hadCur {
			_ = os.Rename(tmpCur, binPath)
		}
		return "", fmt.Errorf("激活回滚快照失败（已保持原文件）: %w", err)
	}

	if hadCur {
		if err := os.Rename(tmpCur, bakPath); err != nil {
			return "", fmt.Errorf("交换旧程序至 .bak 失败: %w", err)
		}
	}
	_ = os.Chmod(binPath, 0755)
	return bakPath, nil
}

func handleRollback(args []string) {
	var binPath string
	for i := 0; i < len(args); i++ {
		if args[i] == "--bin" && i+1 < len(args) {
			binPath = args[i+1]
			i++
		} else if strings.HasPrefix(args[i], "--bin=") {
			binPath = strings.TrimPrefix(args[i], "--bin=")
		}
	}
	target := resolveCubexdBinaryPath(binPath)
	fmt.Printf("↩️  正在校验并回滚主程序: %s\n", target)
	if _, err := performRollback(rollbackOptions{
		BinPath:   target,
		CheckELF:  true,
		SmokeTest: smokeTestBinary,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "❌ 回滚已中止: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("✅ 回滚成功！旧版本已互换回 cubexd.bak（仅保留单份快照）。")
	fmt.Println("   请重启服务生效：/etc/init.d/cubex restart  或  systemctl restart cubexd  或  docker restart cubex")
}

func validateConsolePort(portStr, dataDir string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(portStr))
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("端口 %q 无效，请输入 1~65535 之间的整数", portStr)
	}
	if desc, conflict := reservedCorePortSet[n]; conflict {
		return 0, fmt.Errorf("端口 %d 与 %s 冲突，请更换其他端口", n, desc)
	}
	if dataDir != "" {
		irPath := filepath.Join(dataDir, "config.ir.json")
		if raw, rErr := os.ReadFile(irPath); rErr == nil {
			var ir struct {
				Network struct {
					MixedPort  int `json:"mixed_port"`
					SocksPort  int `json:"socks_port"`
					TProxyPort int `json:"tproxy_port"`
					RedirPort  int `json:"redir_port"`
					ClashPort  int `json:"clash_port"`
					DNSPort    int `json:"dns_port"`
				} `json:"network"`
			}
			if json.Unmarshal(raw, &ir) == nil {
				for name, p := range map[string]int{
					"Mixed": ir.Network.MixedPort,
					"SOCKS": ir.Network.SocksPort,
					"TProxy": ir.Network.TProxyPort,
					"Redir": ir.Network.RedirPort,
					"Clash API": ir.Network.ClashPort,
					"DNS": ir.Network.DNSPort,
				} {
					if p > 0 && p == n {
						return 0, fmt.Errorf("端口 %d 与当前 IR 中的 %s 端口冲突", n, name)
					}
				}
			}
		}
	}
	return n, nil
}

type portPersistPaths struct {
	DataDir      string
	InitScript   string
	LuCIView     string
	ManifestPath string
}

func applyOfflineConsolePort(port int, paths portPersistPaths) ([]string, error) {
	var updated []string
	portStr := strconv.Itoa(port)

	if paths.DataDir != "" {
		if err := os.MkdirAll(paths.DataDir, 0700); err != nil {
			return nil, fmt.Errorf("创建数据目录失败: %w", err)
		}
		portFile := filepath.Join(paths.DataDir, "console-port")
		if err := schema.WriteFileAtomicSecure(portFile, []byte(portStr+"\n")); err != nil {
			return nil, fmt.Errorf("写入 console-port 失败: %w", err)
		}
		updated = append(updated, portFile)
	}

	if paths.InitScript != "" {
		if raw, err := os.ReadFile(paths.InitScript); err == nil {
			next := initListenPortRe.ReplaceAllString(string(raw), fmt.Sprintf(`LISTEN_PORT="%d"`, port))
			if next != string(raw) {
				if err := config.WriteFileAtomic(paths.InitScript, []byte(next), 0755); err != nil {
					return updated, fmt.Errorf("更新 %s 失败: %w", paths.InitScript, err)
				}
				updated = append(updated, paths.InitScript)
			}
		}
	}

	if paths.LuCIView != "" {
		if raw, err := os.ReadFile(paths.LuCIView); err == nil {
			next := luciPortRe.ReplaceAllString(string(raw), "${1}"+portStr+"${2}")
			next = luciDescPortRe.ReplaceAllString(next, "${1}"+portStr)
			if next != string(raw) {
				if err := config.WriteFileAtomic(paths.LuCIView, []byte(next), 0644); err != nil {
					return updated, fmt.Errorf("更新 %s 失败: %w", paths.LuCIView, err)
				}
				updated = append(updated, paths.LuCIView)
			}
		}
	}

	if paths.ManifestPath != "" {
		if raw, err := os.ReadFile(paths.ManifestPath); err == nil {
			var mf map[string]any
			if json.Unmarshal(raw, &mf) == nil {
				mf["listen_port"] = port
				if out, mErr := json.MarshalIndent(mf, "", "  "); mErr == nil {
					if wErr := config.WriteFileAtomic(paths.ManifestPath, out, 0644); wErr == nil {
						updated = append(updated, paths.ManifestPath)
					}
				}
			}
		}
	}
	return updated, nil
}

func handlePort(args []string) {
	explicitDir, rest := parseFlagDir(args)
	if len(rest) < 1 {
		fmt.Println("用法: cubex port <1-65535> [--dir <工作目录>]")
		os.Exit(2)
	}
	workDir := resolveOfflineWorkDir(explicitDir)
	layout := config.ResolveStorageLayout(workDir)
	port, err := validateConsolePort(rest[0], layout.DataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ %v\n", err)
		os.Exit(1)
	}
	paths := portPersistPaths{
		DataDir:      layout.DataDir,
		ManifestPath: layout.ManifestPath,
	}
	if explicitDir == "" {
		paths.InitScript = "/etc/init.d/cubex"
		paths.LuCIView = "/www/luci-static/resources/view/cubex/dashboard.js"
	}
	updated, err := applyOfflineConsolePort(port, paths)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 修改端口失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("✅ 控制台端口已离线更新为 :%d\n", port)
	for _, p := range updated {
		fmt.Printf("   • 已同步: %s\n", p)
	}
	fmt.Println("   请重启服务生效：/etc/init.d/cubex restart  或  systemctl restart cubexd")
}

func resetOfflineConsolePassword(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	authCfg := struct {
		Enabled      bool   `json:"enabled"`
		Salt         string `json:"salt"`
		PasswordHash string `json:"password_hash"`
		UpdatedAt    string `json:"updated_at"`
	}{
		Enabled:   false,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	authBytes, err := json.MarshalIndent(authCfg, "", "  ")
	if err != nil {
		return err
	}
	if err := schema.WriteFileAtomicSecure(filepath.Join(dataDir, "console-auth.json"), authBytes); err != nil {
		return fmt.Errorf("重置 console-auth.json 失败: %w", err)
	}
	sessBytes := []byte("{\n  \"sessions\": {}\n}\n")
	if err := schema.WriteFileAtomicSecure(filepath.Join(dataDir, "console-sessions.json"), sessBytes); err != nil {
		return fmt.Errorf("清空 console-sessions.json 失败: %w", err)
	}
	return nil
}

func handleResetPassword(args []string) {
	explicitDir, _ := parseFlagDir(args)
	dataDir := resolveOfflineDataDir(explicitDir)
	if err := resetOfflineConsolePassword(dataDir); err != nil {
		fmt.Fprintf(os.Stderr, "❌ 离线重置密码失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("✅ 已离线清空控制台密码锁与所有活跃会话 (%s)\n", dataDir)
	fmt.Println("   请重启 cubexd 服务后直接免密进入控制台并重新设置密码。")
}
