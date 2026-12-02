package engine

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestV1008_IPv4ForwardEnsure_NonLinuxSkipped(t *testing.T) {
	called := false
	res := ensureIPv4ForwardWith(
		"windows",
		func(string) (string, error) {
			called = true
			return "0", nil
		},
		func(string, string) error {
			called = true
			return nil
		},
		nil,
	)
	if res.Checked || called {
		t.Fatalf("expected non-linux check to skip without I/O, got %+v (called=%v)", res, called)
	}
}

func TestV1008_IPv4ForwardEnsure_AlreadyEnabled(t *testing.T) {
	writeCalled := false
	res := ensureIPv4ForwardWith(
		"linux",
		func(path string) (string, error) {
			if path != procIPv4ForwardPath {
				t.Fatalf("unexpected sysctl path: %s", path)
			}
			return "1\n", nil
		},
		func(string, string) error {
			writeCalled = true
			return nil
		},
		nil,
	)
	if !res.Checked || !res.AlreadyOn || res.Healed || writeCalled {
		t.Fatalf("expected AlreadyOn=true and no write, got %+v (writeCalled=%v)", res, writeCalled)
	}
}

func TestV1008_IPv4ForwardEnsure_AutoHealFromZero(t *testing.T) {
	var wrotePath, wroteVal string
	var logs []string
	res := ensureIPv4ForwardWith(
		"linux",
		func(string) (string, error) { return "0", nil },
		func(path, val string) error {
			wrotePath = path
			wroteVal = val
			return nil
		},
		func(level, module, msg string) {
			logs = append(logs, level+":"+module+":"+msg)
		},
	)
	if !res.Checked || !res.Healed || res.ReadOnlyWarn || res.Err != nil {
		t.Fatalf("expected Healed=true without warning, got %+v", res)
	}
	if wrotePath != procIPv4ForwardPath || wroteVal != "1" {
		t.Fatalf("expected write %s=\"1\", got %s=%q", procIPv4ForwardPath, wrotePath, wroteVal)
	}
	if len(logs) == 0 || !strings.HasPrefix(logs[0], "INFO:ENGINE:") {
		t.Fatalf("expected INFO:ENGINE heal log, got %v", logs)
	}
}

func TestV1008_IPv4ForwardEnsure_ReadOnlyLXC_NonBlocking(t *testing.T) {
	for _, simErr := range []error{syscall.EROFS, os.ErrPermission} {
		var logs []string
		res := ensureIPv4ForwardWith(
			"linux",
			func(string) (string, error) { return "0", nil },
			func(string, string) error { return simErr },
			func(level, module, msg string) {
				logs = append(logs, level+":"+module+":"+msg)
			},
		)
		if !res.Checked || res.Healed || !res.ReadOnlyWarn || res.Err == nil {
			t.Fatalf("expected ReadOnlyWarn=true for %v, got %+v", simErr, res)
		}
		if len(logs) == 0 || !strings.HasPrefix(logs[0], "WARN:ENGINE:") || !strings.Contains(logs[0], "/etc/sysctl.d/99-cubex.conf") {
			t.Fatalf("expected friendly WARN log mentioning /etc/sysctl.d/99-cubex.conf, got %v", logs)
		}
	}
}

func TestV1008_StartEngineProcess_IPForwardWriteFailDoesNotBlock(t *testing.T) {
	if os.Getenv("CUBEX_TEST_HELPER_SLEEP") == "1" {
		return
	}

	origGOOS := ipForwardGOOS
	origRead := readIPForwardSysctl
	origWrite := writeIPForwardSysctl
	defer func() {
		ipForwardGOOS = origGOOS
		readIPForwardSysctl = origRead
		writeIPForwardSysctl = origWrite
	}()

	ipForwardGOOS = func() string { return "linux" }
	readIPForwardSysctl = func(string) (string, error) { return "0", nil }
	writeCalled := false
	writeIPForwardSysctl = func(string, string) error {
		writeCalled = true
		return syscall.EROFS
	}

	mgr := &Manager{}
	var logs []string
	mgr.SetLogCallback(func(level, module, msg string) {
		logs = append(logs, level+":"+msg)
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestV1008_StartEngineProcess_IPForwardWriteFailDoesNotBlock$")
	cmd.Env = append(os.Environ(), "CUBEX_TEST_HELPER_SLEEP=1")

	pipeWG, err := mgr.startEngineProcess("singbox", cmd)
	if err != nil {
		t.Fatalf("startEngineProcess must NOT block when ip_forward write fails (EROFS), got err: %v", err)
	}
	if pipeWG != nil {
		pipeWG.Wait()
	}
	_ = cmd.Wait()

	if !writeCalled {
		t.Fatal("expected startEngineProcess to invoke ip_forward write attempt before launching process")
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "WARN:") {
		t.Fatalf("expected friendly warning log on EROFS, got %v", logs)
	}
}
