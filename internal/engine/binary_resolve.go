package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// CoreBinaryError describes why a dual-core executable ("sing-box" or "mihomo")
// could not be resolved or safely executed on the current platform.
type CoreBinaryError struct {
	BinName      string
	ResolvedPath string
	Reason       string
	Candidates   []string
	Missing      bool
	Incompatible bool
}

func (e *CoreBinaryError) Error() string {
	if e == nil {
		return ""
	}
	if e.ResolvedPath != "" {
		return fmt.Sprintf("%s (%s): %s", e.Reason, e.ResolvedPath, strings.Join(e.Candidates, ", "))
	}
	return fmt.Sprintf("%s (已检索: %s)", e.Reason, strings.Join(e.Candidates, ", "))
}

// NormalizeCoreBinName normalizes logical engine/binary identifiers ("singbox"/"sing-box", "mihomo")
// into the expected base filename on disk.
func NormalizeCoreBinName(binName string) string {
	raw := strings.TrimSpace(binName)
	raw = strings.TrimSuffix(raw, ".exe")
	switch strings.ToLower(raw) {
	case "singbox", "sing-box":
		return "sing-box"
	case "mihomo", "clash", "clash.meta":
		return "mihomo"
	default:
		return raw
	}
}

func appendUniqueCandidate(list []string, seen map[string]struct{}, p string) []string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return list
	}
	if _, ok := seen[clean]; ok {
		return list
	}
	seen[clean] = struct{}{}
	return append(list, clean)
}

func expectedELFMachineForGOARCH(goarch string) (uint16, bool) {
	switch goarch {
	case "amd64":
		return 62, true // EM_X86_64
	case "386":
		return 3, true // EM_386
	case "arm64":
		return 183, true // EM_AARCH64
	case "arm":
		return 40, true // EM_ARM
	case "riscv64":
		return 243, true // EM_RISCV
	default:
		return 0, false
	}
}

func inspectExecutableCandidate(path string) (ok bool, incompatibleReason string) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false, ""
	}

	if runtime.GOOS != "windows" {
		if info.Mode()&0111 == 0 {
			_ = os.Chmod(path, info.Mode()|0755)
			if reInfo, rErr := os.Stat(path); rErr != nil || reInfo.Mode()&0111 == 0 {
				return false, fmt.Sprintf("目标内核二进制缺少可执行权限 (+x): %s", path)
			}
		}

		f, fErr := os.Open(path)
		if fErr != nil {
			return false, fmt.Sprintf("无法读取目标内核二进制 (%v)", fErr)
		}
		var hdr [20]byte
		n, _ := f.Read(hdr[:])
		_ = f.Close()

		if n >= 2 && hdr[0] == 'M' && hdr[1] == 'Z' {
			return false, fmt.Sprintf("目标内核二进制格式不兼容 (检测到 Windows PE 可执行文件，当前运行环境为 %s/%s)", runtime.GOOS, runtime.GOARCH)
		}
		if runtime.GOOS == "linux" && n >= 20 && hdr[0] == 0x7f && hdr[1] == 'E' && hdr[2] == 'L' && hdr[3] == 'F' {
			// Verify little-endian ELF e_machine matches runtime.GOARCH
			if expectedMachine, known := expectedELFMachineForGOARCH(runtime.GOARCH); known {
				machine := uint16(hdr[18]) | (uint16(hdr[19]) << 8)
				if machine != expectedMachine {
					return false, fmt.Sprintf("目标内核二进制架构不兼容 (ELF machine=%d, 当前系统要求=%s)", machine, runtime.GOARCH)
				}
			}
		}
	}

	return true, ""
}

// ResolveCoreBinaryPath is the single source of truth for resolving dual-core binaries
// across workDir, executable dir (and ../bin), /app/bin, and PATH, verifying permissions
// and binary architecture compatibility on Linux before launching or switching engines.
func ResolveCoreBinaryPath(workDir, binName string) (string, error) {
	normName := NormalizeCoreBinName(binName)
	if normName == "" {
		return "", &CoreBinaryError{
			BinName: binName,
			Reason:  "目标内核名称为空，无法解析二进制路径",
			Missing: true,
		}
	}

	fileName := normName
	if runtime.GOOS == "windows" {
		fileName = normName + ".exe"
	}

	candidates := make([]string, 0, 12)
	seen := make(map[string]struct{}, 12)

	wd := strings.TrimSpace(workDir)
	if wd != "" {
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(wd, "bin", fileName))
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(wd, "bin", runtime.GOARCH, fileName))
		if runtime.GOOS == "windows" {
			candidates = appendUniqueCandidate(candidates, seen, filepath.Join(wd, "bin", "windows", fileName))
		}
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(wd, fileName))
	}

	if exePath, err := os.Executable(); err == nil && exePath != "" {
		exeDir := filepath.Dir(exePath)
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(exeDir, "bin", fileName))
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(exeDir, "bin", runtime.GOARCH, fileName))
		if runtime.GOOS == "windows" {
			candidates = appendUniqueCandidate(candidates, seen, filepath.Join(exeDir, "bin", "windows", fileName))
		}
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(exeDir, fileName))
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(exeDir, "..", "bin", fileName))
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join(exeDir, "..", "bin", runtime.GOARCH, fileName))
	}

	if runtime.GOOS != "windows" {
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join("/app/bin", fileName))
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join("/usr/local/bin", fileName))
		candidates = appendUniqueCandidate(candidates, seen, filepath.Join("/usr/bin", fileName))
	}

	if lookedUp, err := exec.LookPath(fileName); err == nil && lookedUp != "" {
		candidates = appendUniqueCandidate(candidates, seen, lookedUp)
	}

	var lastIncompatPath string
	var lastIncompatReason string
	for _, c := range candidates {
		ok, incompat := inspectExecutableCandidate(c)
		if ok {
			return c, nil
		}
		if incompat != "" && lastIncompatReason == "" {
			lastIncompatPath = c
			lastIncompatReason = incompat
		}
	}

	if lastIncompatReason != "" {
		return "", &CoreBinaryError{
			BinName:      normName,
			ResolvedPath: lastIncompatPath,
			Reason:       lastIncompatReason,
			Candidates:   candidates,
			Incompatible: true,
		}
	}

	return "", &CoreBinaryError{
		BinName:    normName,
		Reason:     fmt.Sprintf("目标内核二进制缺失 (%s 未在运行目录 bin/、可执行文件目录及 PATH 中找到)", normName),
		Candidates: candidates,
		Missing:    true,
	}
}
