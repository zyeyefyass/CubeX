//go:build windows

package diagnostics

import (
	"syscall"
	"unsafe"
)

var (
	kernel32DLL           = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceW = kernel32DLL.NewProc("GetDiskFreeSpaceExW")
)

func getFreeDiskBytesOS(dir string) (uint64, error) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var freeBytesAvailable uint64
	r1, _, callErr := procGetDiskFreeSpaceW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeBytesAvailable)),
		0,
		0,
	)
	if r1 == 0 {
		return 0, callErr
	}
	return freeBytesAvailable, nil
}
