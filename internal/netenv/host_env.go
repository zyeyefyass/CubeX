package netenv

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// FindHostBinary resolves a host/container binary via PATH first, then standard sbin/bin fallback paths.
func FindHostBinary(name string, extraDirs ...string) (string, bool) {
	if p, err := exec.LookPath(name); err == nil && strings.TrimSpace(p) != "" {
		return p, true
	}
	dirs := append([]string{"/usr/sbin", "/sbin", "/usr/local/sbin", "/usr/bin", "/bin"}, extraDirs...)
	for _, d := range dirs {
		cand := filepath.Join(d, name)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand, true
		}
	}
	return "", false
}

// IsContainerRuntimeEnv checks container marker files or supervised runtime flags.
func IsContainerRuntimeEnv() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return os.Getenv("CUBEX_SUPERVISED") == "1"
}

// IsContainerEnvironment checks whether the daemon is running inside Docker/LXC/Podman.
func IsContainerEnvironment() bool {
	if IsContainerRuntimeEnv() {
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}
	if raw, err := os.ReadFile("/proc/1/environ"); err == nil {
		lower := strings.ToLower(string(raw))
		if strings.Contains(lower, "container=lxc") || strings.Contains(lower, "container=docker") || strings.Contains(lower, "container=podman") {
			return true
		}
	}
	return false
}

// SyncFirewallDNSGuardRules applies or removes iptables/ip6tables 53/853 DNS leak guard fallback rules
// using resolved sbin paths without failing if a binary is absent.
func SyncFirewallDNSGuardRules(ctx context.Context, cleanup bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ipt, ok := FindHostBinary("iptables"); ok {
		for _, proto := range []string{"tcp", "udp"} {
			if cleanup {
				_ = exec.CommandContext(ctx, ipt, "-D", "OUTPUT", "-p", proto, "--dport", "853", "-j", "REJECT").Run()
			} else {
				if exec.CommandContext(ctx, ipt, "-C", "OUTPUT", "-p", proto, "--dport", "853", "-j", "REJECT").Run() != nil {
					_ = exec.CommandContext(ctx, ipt, "-A", "OUTPUT", "-p", proto, "--dport", "853", "-j", "REJECT").Run()
				}
			}
		}
	}
	if ip6t, ok := FindHostBinary("ip6tables"); ok {
		for _, rule := range [][2]string{
			{"tcp", "853"},
			{"udp", "853"},
			{"udp", "53"},
			{"tcp", "53"},
		} {
			if cleanup {
				_ = exec.CommandContext(ctx, ip6t, "-D", "OUTPUT", "-p", rule[0], "--dport", rule[1], "-j", "REJECT").Run()
			} else {
				if exec.CommandContext(ctx, ip6t, "-C", "OUTPUT", "-p", rule[0], "--dport", rule[1], "-j", "REJECT").Run() != nil {
					_ = exec.CommandContext(ctx, ip6t, "-A", "OUTPUT", "-p", rule[0], "--dport", rule[1], "-j", "REJECT").Run()
				}
			}
		}
	}
}
