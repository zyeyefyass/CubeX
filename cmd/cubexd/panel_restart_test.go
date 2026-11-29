package main

import (
	"errors"
	"strings"
	"testing"
)

func TestDetectAndRestartHostService_SystemdCubexService(t *testing.T) {
	var started []string
	deps := hostServiceDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "systemctl" {
				return "/usr/bin/systemctl", nil
			}
			return "", errors.New("not found")
		},
		runCheck: func(name string, args ...string) error {
			if name == "systemctl" && len(args) == 3 && args[0] == "is-active" && args[2] == "cubex.service" {
				return nil
			}
			return errors.New("inactive")
		},
		startCmd: func(name string, args ...string) error {
			started = append(started, name+" "+strings.Join(args, " "))
			return nil
		},
		fileExists: func(string) bool { return false },
	}

	svc, ok := detectAndRestartHostService(deps)
	if !ok || svc != "cubex.service" {
		t.Fatalf("expected cubex.service detected, got (%q, %v)", svc, ok)
	}
	if len(started) != 1 || started[0] != "systemctl restart --no-block cubex.service" {
		t.Fatalf("unexpected restart command: %v", started)
	}
}

func TestDetectAndRestartHostService_SystemdCubexdFallback(t *testing.T) {
	var started []string
	deps := hostServiceDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "systemctl" {
				return "/usr/bin/systemctl", nil
			}
			return "", errors.New("not found")
		},
		runCheck: func(name string, args ...string) error {
			if name == "systemctl" && len(args) == 2 && args[0] == "cat" && args[1] == "cubexd.service" {
				return nil
			}
			return errors.New("not active or missing")
		},
		startCmd: func(name string, args ...string) error {
			started = append(started, name+" "+strings.Join(args, " "))
			return nil
		},
		fileExists: func(string) bool { return false },
	}

	svc, ok := detectAndRestartHostService(deps)
	if !ok || svc != "cubexd.service" {
		t.Fatalf("expected cubexd.service detected via cat, got (%q, %v)", svc, ok)
	}
	if len(started) != 1 || started[0] != "systemctl restart --no-block cubexd.service" {
		t.Fatalf("unexpected restart command: %v", started)
	}
}

func TestDetectAndRestartHostService_OpenRC(t *testing.T) {
	var started []string
	deps := hostServiceDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "rc-service" {
				return "/sbin/rc-service", nil
			}
			return "", errors.New("not found")
		},
		runCheck: func(string, ...string) error { return errors.New("unused") },
		startCmd: func(name string, args ...string) error {
			started = append(started, name+" "+strings.Join(args, " "))
			return nil
		},
		fileExists: func(path string) bool { return path == "/etc/init.d/cubex" },
	}

	svc, ok := detectAndRestartHostService(deps)
	if !ok || svc != "openrc:cubex" {
		t.Fatalf("expected openrc:cubex, got (%q, %v)", svc, ok)
	}
	if len(started) != 1 || started[0] != "rc-service cubex restart" {
		t.Fatalf("unexpected restart command: %v", started)
	}
}

func TestDetectAndRestartHostService_ProcdAndNone(t *testing.T) {
	var started []string
	procdDeps := hostServiceDeps{
		lookPath:   func(string) (string, error) { return "", errors.New("no systemd/openrc") },
		runCheck:   func(string, ...string) error { return errors.New("unused") },
		startCmd:   func(name string, args ...string) error { started = append(started, name+" "+strings.Join(args, " ")); return nil },
		fileExists: func(path string) bool { return path == "/etc/init.d/cubex" },
	}

	svc, ok := detectAndRestartHostService(procdDeps)
	if !ok || svc != "procd:cubex" {
		t.Fatalf("expected procd:cubex, got (%q, %v)", svc, ok)
	}
	if len(started) != 1 || started[0] != "/etc/init.d/cubex restart" {
		t.Fatalf("unexpected procd restart command: %v", started)
	}

	noneDeps := hostServiceDeps{
		lookPath:   func(string) (string, error) { return "", errors.New("none") },
		runCheck:   func(string, ...string) error { return errors.New("none") },
		startCmd:   func(string, ...string) error { return errors.New("none") },
		fileExists: func(string) bool { return false },
	}
	if svc, ok := detectAndRestartHostService(noneDeps); ok || svc != "" {
		t.Fatalf("expected no service detected, got (%q, %v)", svc, ok)
	}
}
