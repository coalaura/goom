package main

import (
	"errors"
	"slices"
	"syscall"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"goom/internal/tray"

	"golang.org/x/sys/windows"
)

const (
	snapshotBytes = 4 << 20
	maxName       = tray.MaxName
	noSession     = ^uint32(0)
	exitCodeOOM   = 0x474F4F4D // "GOOM"
)

// PERFORMANCE_INFORMATION contains page counts, followed by three DWORDs.
type performanceInfo struct {
	size                                            uint32
	commit, limit, peak, physical, available, cache uintptr
	kernel, paged, nonpaged, pageSize               uintptr
	handles, processes, threads                     uint32
}

type native struct {
	performanceInfo
	buffer                            []byte
	self                              uint32
	service                           bool
	user                              *profile
	returned                          uint32
	owner                             [32]uint64
	path                              [32768]uint16
	lower                             [maxName * utf8.UTFMax]byte
	created, exited, kernel, userTime windows.Filetime
	critical                          uint32
	queryAccess                       uint32
	token                             windows.Token
	active                            windows.Token
	session                           uint32
}

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	performance      = kernel32.NewProc("K32GetPerformanceInfo")
	isCritical       = kernel32.NewProc("IsProcessCritical")
	terminateProcess = kernel32.NewProc("TerminateProcess")

	querySystem = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQuerySystemInformation")
	queryUser   = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQueryUserToken")

	errUnverified = errors.New("could not verify safe target")
	errTerminate  = errors.New("termination request failed")
	errChanged    = errors.New("identity, settings or pressure changed")
)

func (stats *performanceInfo) sample() memory {
	stats.size = uint32(unsafe.Sizeof(*stats))

	result, _, _ := syscall.SyscallN(performance.Addr(), uintptr(unsafe.Pointer(stats)), uintptr(stats.size))
	if result == 0 {
		return memory{}
	}

	page := uint64(stats.pageSize)

	return memory{uint64(stats.commit) * page, uint64(stats.limit) * page, uint64(stats.physical) * page}
}

func (system *native) snapshot(dst []process, minimum uint64) ([]process, bool) {
	// One bulk query instead of opening every process. Reject partial results.
	// Keep NTSTATUS unboxed even on a recurring buffer overflow.
	status, _, _ := syscall.SyscallN(querySystem.Addr(), windows.SystemProcessInformation, uintptr(unsafe.Pointer(&system.buffer[0])), uintptr(len(system.buffer)), uintptr(unsafe.Pointer(&system.returned)))
	if status != 0 || system.returned > uint32(len(system.buffer)) {
		return dst, false
	}

	data := system.buffer[:system.returned]

	for len(data) >= int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{})) {
		entry := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&data[0]))

		pid := uint32(entry.UniqueProcessID)
		private := uint64(entry.PrivatePageCount)

		if entry.SessionID == system.user.session && pid != system.self && pid > 4 && private >= minimum && entry.CreateTime > 0 {
			if len(dst) == cap(dst) {
				return dst, false
			}

			index := len(dst)
			dst = dst[:index+1]
			dst[index] = process{pid: pid, created: uint64(entry.CreateTime), private: private}
		}

		offset := entry.NextEntryOffset
		if offset == 0 {
			return dst, true
		}

		if offset < uint32(unsafe.Sizeof(*entry)) || offset > uint32(len(data)) || offset%8 != 0 {
			return dst, false
		}

		data = data[offset:]
	}

	return dst, false
}

func (system *native) eligible(proc *process, config *Config) bool {
	_, err := system.verifiedName(proc, config)

	return err == nil
}

func (system *native) verifiedName(proc *process, config *Config) ([]uint16, error) {
	handle, err := windows.OpenProcess(system.queryAccess, false, proc.pid)
	if err != nil {
		return nil, err
	}

	defer windows.CloseHandle(handle)

	return system.verify(handle, proc, config)
}

func (system *native) verify(handle windows.Handle, proc *process, config *Config) ([]uint16, error) {
	err := windows.GetProcessTimes(handle, &system.created, &system.exited, &system.kernel, &system.userTime)
	if err != nil {
		return nil, err
	}

	created := uint64(system.created.HighDateTime)<<32 | uint64(system.created.LowDateTime)
	if proc.created == 0 || proc.created != created || proc.pid == system.self {
		return nil, errUnverified
	}

	if !system.nonCritical(handle) {
		return nil, errUnverified
	}

	err = windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &system.token)
	if err != nil {
		return nil, err
	}

	owned := system.matches(system.token)
	system.token.Close()

	if !owned {
		return nil, errUnverified
	}

	system.returned = uint32(len(system.path))

	err = windows.QueryFullProcessImageName(handle, 0, &system.path[0], &system.returned)
	if err != nil {
		return nil, err
	}

	name := baseName(system.path[:system.returned])
	if !system.allowed(name, config) {
		return nil, errUnverified
	}

	return name, nil
}

func (system *native) checkCritical(handle windows.Handle) bool {
	system.critical = 1

	ok, _, _ := syscall.SyscallN(isCritical.Addr(), uintptr(handle), uintptr(unsafe.Pointer(&system.critical)))

	return ok != 0 && system.critical == 0
}

func (system *native) allowed(name []uint16, config *Config) bool {
	if len(name) == 0 || len(name) > maxName {
		return false
	}

	lower := system.lower[:0]

	for index := 0; index < len(name); index++ {
		char := rune(name[index])
		if utf16.IsSurrogate(char) {
			index++
			if index == len(name) {
				return false
			}

			char = utf16.DecodeRune(char, rune(name[index]))
			if char == utf8.RuneError {
				return false
			}
		}

		lower = utf8.AppendRune(lower, unicode.ToLower(char))
	}

	// excluded only reads this temporary view before the next image query.
	return !config.excluded(unsafe.String(&lower[0], len(lower)))
}

func (system *native) matches(token windows.Token) bool {
	err := windows.GetTokenInformation(token, windows.TokenSessionId, (*byte)(unsafe.Pointer(&system.session)), 4, &system.returned)
	if err != nil || system.session != system.user.session {
		return false
	}

	buffer := unsafe.Pointer(&system.owner[0])

	err = windows.GetTokenInformation(token, windows.TokenUser, (*byte)(buffer), uint32(unsafe.Sizeof(system.owner)), &system.returned)
	if err != nil {
		return false
	}

	owner := (*windows.Tokenuser)(buffer).User.Sid

	return owner != nil && system.user.sid.Equals(owner)
}

func (system *native) stillActive() bool {
	if !system.service {
		return true
	}

	session := windows.WTSGetActiveConsoleSessionId()
	if session != system.user.session {
		return false
	}

	if !consoleToken(session, &system.active) {
		return false
	}

	match := system.matches(system.active)
	system.active.Close()

	return match
}

func (system *native) warn(proc *process, config *Config) {
	entry := event{notice: tray.Growth, pid: proc.pid, private: proc.private}

	name, _ := system.verifiedName(proc, config)
	copy(entry.name[:], name)

	system.user.log.send(entry)
}

func newNative(service bool) (*native, error) {
	// Resolve pressure-only calls before the system runs short of commit.
	critical, access := criticalAPI()
	procedures := []*windows.LazyProc{performance, critical, querySystem, terminateProcess}

	if service {
		procedures = append(procedures, queryUser)
	}

	for _, procedure := range procedures {
		err := procedure.Find()
		if err != nil {
			return nil, err
		}
	}

	system := &native{buffer: make([]byte, snapshotBytes), self: windows.GetCurrentProcessId(), service: service, queryAccess: access}

	// Warm the lazy x/sys bindings even if no process is large enough at startup.
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, system.self)
	if err != nil {
		return nil, err
	}

	defer windows.CloseHandle(handle)

	_, _ = windows.WaitForSingleObject(handle, 0)
	_ = windows.GetProcessTimes(handle, &system.created, &system.exited, &system.kernel, &system.userTime)
	system.returned = uint32(len(system.path))
	_ = windows.QueryFullProcessImageName(handle, 0, &system.path[0], &system.returned)

	return system, nil
}

func consoleToken(session uint32, token *windows.Token) bool {
	// ERROR_NO_TOKEN is normal while logged out. Avoid boxing it on every retry.
	result, _, _ := syscall.SyscallN(queryUser.Addr(), uintptr(session), uintptr(unsafe.Pointer(token)))

	return result != 0
}

func terminate(handle windows.Handle, entry *event) error {
	result, _, errno := syscall.SyscallN(terminateProcess.Addr(), uintptr(handle), exitCodeOOM)
	if result == 0 {
		entry.code = errno

		return errTerminate
	}

	return nil
}

func baseName(path []uint16) []uint16 {
	for index, p := range slices.Backward(path) {
		if p == '\\' || p == '/' {
			return path[index+1:]
		}
	}

	return path
}
