package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	trayPipePrefix        = `\\.\pipe\goom-tray-`
	trayAccess            = windows.FILE_GENERIC_READ | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_DATA
	jobListAttribute      = 0x0002000d // PROC_THREAD_ATTRIBUTE_JOB_LIST, Windows 10+
	trayPause        byte = 1
	trayResume       byte = 2
)

type trayChild struct {
	job       windows.Handle
	process   windows.ProcessInformation
	pipe      windows.Handle
	connected bool
}

var errTrayExit = errors.New("tray process exited")

func (user *profile) serveTray() error {
	var child trayChild

	defer child.close()

	key := rand.Text()

	pipe, err := newTrayPipe(user.token, key)
	if err != nil {
		return err
	}

	child.pipe = pipe
	user.log.nextAlert() // Discard events from before this tray started.

	err = child.start(user, key)
	if err != nil {
		return err
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	deadline := time.Now().Add(15 * time.Second)

	var (
		update     trayUpdate
		written    uint32
		nextUpdate time.Time
		command    [1]byte
	)

	for {
		select {
		case <-user.stop:
			return nil
		case now := <-ticker.C:
			state, err := windows.WaitForSingleObject(child.process.Process, 0)
			if err != nil {
				return err
			}

			if state == windows.WAIT_OBJECT_0 {
				return errTrayExit
			}

			if !child.connected {
				err = windows.ConnectNamedPipe(pipe, nil)
				if errors.Is(err, windows.ERROR_PIPE_LISTENING) && now.Before(deadline) {
					continue
				}

				if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
					return err
				}

				var pid uint32

				err = windows.GetNamedPipeClientProcessId(pipe, &pid)
				if err != nil || pid != child.process.ProcessId {
					return errUnverified
				}

				child.connected = true
			}

			if user.service {
				err = user.readTrayRequest(pipe, &command)
				if err != nil {
					return err
				}
			}

			if now.Before(nextUpdate) {
				continue
			}

			nextUpdate = now.Add(time.Second)
			update = user.log.nextAlert()
			update.Status = user.status.Load()

			if user.service {
				update.Status |= statusService
			}

			err = windows.WriteFile(pipe, update.bytes(), &written, nil)
			if err != nil {
				return err
			}

			// A full nonblocking message pipe writes zero bytes. Restart a stuck UI.
			if written == 0 {
				return windows.ERROR_TIMEOUT
			}
		}
	}
}

// Only the verified child can request a change, and only to the pause state.
func (user *profile) readTrayRequest(pipe windows.Handle, command *[1]byte) error {
	var read uint32

	err := windows.ReadFile(pipe, command[:], &read, nil)
	if errors.Is(err, windows.ERROR_NO_DATA) {
		return nil
	}

	if err != nil {
		return err
	}

	if read != 1 || command[0] != trayPause && command[0] != trayResume {
		return windows.ERROR_INVALID_DATA
	}

	select {
	case user.tray <- trayRequest{user: user, paused: command[0] == trayPause}:
	case <-user.stop:
	}

	return nil
}

func (child *trayChild) close() {
	// EOF lets the shell icon be removed normally. Closing the job also covers
	// a hung UI or an abrupt exit of the monitor itself.
	if child.pipe != 0 {
		windows.CloseHandle(child.pipe)
	}

	process := child.process.Process
	if process != 0 {
		_, _ = windows.WaitForSingleObject(process, 1500)
	}

	if child.job != 0 {
		windows.CloseHandle(child.job)
	}

	if process != 0 {
		_, _ = windows.WaitForSingleObject(process, 1500)
		windows.CloseHandle(process)
	}
}

func (child *trayChild) start(user *profile, key string) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}

	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}

	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{path, "--tray", key}))
	if err != nil {
		return err
	}

	child.job, err = windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}

	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION

	// The log viewer and elevated uninstaller must outlive the tray.
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK

	_, err = windows.SetInformationJobObject(child.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		return err
	}

	// Associate the job at creation: there must be no orphan window between
	// creating the process and assigning it to the job.
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return err
	}

	defer attributes.Delete()

	err = attributes.Update(jobListAttribute, unsafe.Pointer(&child.job), unsafe.Sizeof(child.job))
	if err != nil {
		return err
	}

	var info windows.StartupInfoEx

	info.Cb = uint32(unsafe.Sizeof(info))
	info.ProcThreadAttributeList = attributes.List()

	flags := uint32(windows.CREATE_NO_WINDOW | windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)

	if user.service {
		err = user.launchTray(app, command, flags, &info.StartupInfo, &child.process)
	} else {
		err = windows.CreateProcess(app, command, nil, nil, false, flags, nil, nil, &info.StartupInfo, &child.process)
	}

	if err != nil {
		return err
	}

	return windows.CloseHandle(child.process.Thread)
}

func (user *profile) launchTray(app, command *uint16, flags uint32, info *windows.StartupInfo, process *windows.ProcessInformation) error {
	var token windows.Token

	err := windows.DuplicateTokenEx(user.token, windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE|windows.TOKEN_ASSIGN_PRIMARY, nil, windows.SecurityImpersonation, windows.TokenPrimary, &token)
	if err != nil {
		return err
	}

	defer token.Close()

	var environment *uint16

	err = windows.CreateEnvironmentBlock(&environment, token, false)
	if err != nil {
		return err
	}

	defer windows.DestroyEnvironmentBlock(environment)

	info.Desktop, err = windows.UTF16PtrFromString(`winsta0\default`)
	if err != nil {
		return err
	}

	if user.session != windows.WTSGetActiveConsoleSessionId() {
		return errChanged
	}

	return windows.CreateProcessAsUser(token, app, command, nil, nil, false, flags, environment, nil, info, process)
}

func newTrayPipe(token windows.Token, key string) (windows.Handle, error) {
	groups, err := token.GetTokenGroups()
	if err != nil {
		return 0, err
	}

	var logon *windows.SID

	for _, group := range groups.AllGroups() {
		if group.Attributes&windows.SE_GROUP_LOGON_ID == windows.SE_GROUP_LOGON_ID {
			logon = group.Sid

			break
		}
	}

	if logon == nil {
		return 0, errUnverified
	}

	name, err := windows.UTF16PtrFromString(trayPipePrefix + key)
	if err != nil {
		return 0, err
	}

	// WRITE_DATA permits commands without granting GENERIC_WRITE's pipe creation right.
	acl := fmt.Sprintf("D:P(A;;GA;;;SY)(A;;0x%x;;;%s)", trayAccess, logon.String())

	descriptor, err := windows.SecurityDescriptorFromString(acl)
	if err != nil {
		return 0, err
	}

	security := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	security.Length = uint32(unsafe.Sizeof(security))

	mode := uint32(windows.PIPE_TYPE_MESSAGE | windows.PIPE_READMODE_MESSAGE | windows.PIPE_NOWAIT | windows.PIPE_REJECT_REMOTE_CLIENTS)

	return windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE, mode, 1, 8192, 256, 0, &security)
}
