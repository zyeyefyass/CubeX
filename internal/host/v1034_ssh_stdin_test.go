package host

import (
	"strings"
	"testing"
)

func TestV1034_PrepareSSHExecCmd(t *testing.T) {
	shortCmd := "echo ok"
	if cmd, stdin := prepareSSHExecCmd(shortCmd, false); cmd != shortCmd || stdin != "" {
		t.Fatalf("short cmd should stay direct exec, got cmd=%q stdin=%q", cmd, stdin)
	}

	longCmd := strings.Repeat("echo line\n", 500)
	longCmd = strings.TrimSuffix(longCmd, "\n")
	cmd, stdin := prepareSSHExecCmd(longCmd, false)
	if cmd != "sh -s" {
		t.Fatalf("expected long cmd to switch to 'sh -s', got %q", cmd)
	}
	if !strings.HasSuffix(stdin, "\n") || len(stdin) != len(longCmd)+1 {
		t.Fatalf("expected trailing newline appended to stdin payload, got len=%d", len(stdin))
	}

	if cmd2, stdin2 := prepareSSHExecCmd(longCmd, true); cmd2 != longCmd || stdin2 != "" {
		t.Fatalf("must not override existing stdin, got cmd=%q stdin=%q", cmd2, stdin2)
	}

	sudoCmd := "sudo -S sh -c '" + strings.Repeat("echo x;", 700) + "'"
	if cmd3, stdin3 := prepareSSHExecCmd(sudoCmd, false); cmd3 != sudoCmd || stdin3 != "" {
		t.Fatalf("must not convert sudo -S command consuming stdin, got cmd=%q stdin=%q", cmd3, stdin3)
	}
}
