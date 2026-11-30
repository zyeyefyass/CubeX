//go:build !linux

package engine

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureSysProcAttr(cmd *exec.Cmd) {}

func signalProcessGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return nil
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return nil
	}
	if sig == syscall.SIGKILL {
		if kErr := p.Kill(); kErr != nil && !errors.Is(kErr, os.ErrProcessDone) {
			return kErr
		}
		return nil
	}
	if sErr := p.Signal(sig); sErr != nil {
		if errors.Is(sErr, os.ErrProcessDone) {
			return nil
		}
		if kErr := p.Kill(); kErr != nil && !errors.Is(kErr, os.ErrProcessDone) {
			return kErr
		}
	}
	return nil
}
