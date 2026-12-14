//go:build legacy

package main

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var queryProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationProcess")

func (system *native) nonCritical(handle windows.Handle) bool {
	if system.queryAccess != windows.PROCESS_QUERY_INFORMATION {
		return system.checkCritical(handle)
	}

	// ProcessBreakOnTermination is the ULONG behind IsProcessCritical.
	system.critical = 1
	system.returned = 0

	size := unsafe.Sizeof(system.critical)
	status, _, _ := syscall.SyscallN(queryProcess.Addr(), uintptr(handle), windows.ProcessBreakOnTermination, uintptr(unsafe.Pointer(&system.critical)), size, uintptr(unsafe.Pointer(&system.returned)))

	return status == 0 && system.returned == uint32(size) && system.critical == 0
}

func criticalAPI() (*windows.LazyProc, uint32) {
	// Only fall back when the API is absent, never after a failed query.
	if isCritical.Find() != nil {
		return queryProcess, windows.PROCESS_QUERY_INFORMATION
	}

	return isCritical, windows.PROCESS_QUERY_LIMITED_INFORMATION
}
