//go:build !legacy

package main

import "golang.org/x/sys/windows"

func (system *native) nonCritical(handle windows.Handle) bool {
	return system.checkCritical(handle)
}

func criticalAPI() (*windows.LazyProc, uint32) {
	return isCritical, windows.PROCESS_QUERY_LIMITED_INFORMATION
}
