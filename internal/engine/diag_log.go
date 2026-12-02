package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	diagPEMRegex    = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	diagBearerRegex = regexp.MustCompile(`(?i)(Bearer\s+|PVEAPIToken=)[^\s;"']+`)
	diagKVRegex     = regexp.MustCompile(`(?i)(password|passwd|api_token|ssh_private_key|private_key|secret|token)(\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&}]+)`)
)

func scrubDiagLogLine(msg string) string {
	out := diagPEMRegex.ReplaceAllString(msg, "******")
	out = diagBearerRegex.ReplaceAllString(out, "${1}******")
	return diagKVRegex.ReplaceAllString(out, "${1}${2}******")
}

const defaultDiagLogMaxBytes int64 = 2 * 1024 * 1024 // 2 MiB active + 2 MiB rotated (.1) <= 4 MiB ceiling

// boundedDiagLogger persists critical core diagnostics (DNS/DoH/dial failures & abnormal exits)
// into <workDir>/data/logs/core-diag.log with strict bounded size rotation to prevent disk bloat.
type boundedDiagLogger struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
}

func newBoundedDiagLogger(logPath string, maxBytes int64) *boundedDiagLogger {
	if maxBytes <= 0 {
		maxBytes = defaultDiagLogMaxBytes
	}
	return &boundedDiagLogger{
		path:     logPath,
		maxBytes: maxBytes,
	}
}

func (l *boundedDiagLogger) WriteLine(level, module, msg string) {
	if l == nil || strings.TrimSpace(l.path) == "" {
		return
	}
	clean := scrubDiagLogLine(strings.TrimSpace(msg))
	if clean == "" {
		return
	}
	line := fmt.Sprintf("%s [%s] [%s] %s\n", time.Now().Format(time.RFC3339), level, module, clean)

	l.mu.Lock()
	defer l.mu.Unlock()

	_ = os.MkdirAll(filepath.Dir(l.path), 0700)
	if st, err := os.Stat(l.path); err == nil && st.Size()+int64(len(line)) > l.maxBytes {
		backup := l.path + ".1"
		_ = os.Remove(backup)
		_ = os.Rename(l.path, backup)
	}

	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

func (m *Manager) writeDiagLog(level, module, msg string) {
	if m == nil || strings.TrimSpace(m.workDir) == "" {
		return
	}
	m.diagLogOnce.Do(func() {
		logPath := filepath.Join(m.storageLayout().DataDir, "logs", "core-diag.log")
		m.diagLogger = newBoundedDiagLogger(logPath, defaultDiagLogMaxBytes)
	})
	if m.diagLogger != nil {
		m.diagLogger.WriteLine(level, module, msg)
	}
}

func isDNSDiagRelevantLine(lower string) bool {
	return strings.Contains(lower, "dns") ||
		strings.Contains(lower, "doh") ||
		strings.Contains(lower, "nameserver") ||
		strings.Contains(lower, "dial") ||
		strings.Contains(lower, "servfail") ||
		strings.Contains(lower, "dns-query") ||
		strings.Contains(lower, "hysteria") ||
		strings.Contains(lower, "quic") ||
		strings.Contains(lower, "outbound/") ||
		strings.Contains(lower, "handshake") ||
		strings.Contains(lower, "x509:") ||
		strings.Contains(lower, "authenticate")
}
