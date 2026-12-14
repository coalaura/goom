package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"goom/internal/tray"

	"golang.org/x/sys/windows"
)

type profile struct {
	service bool
	session uint32
	sid     *windows.SID
	token   windows.Token
	path    string
	log     logger
	config  atomic.Pointer[Config]
	status  atomic.Uint32
	tray    chan<- trayRequest
	stop    chan struct{}
	failed  atomic.Bool
}

func (user *profile) run() {
	defer user.token.Close()

	// Open and use profile files only as their owner, even for LocalSystem.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	err := windows.SetThreadToken(nil, user.token)
	if err != nil {
		user.failed.Store(true)

		return
	}

	defer revert()

	root, err := os.OpenRoot(user.path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		user.failed.Store(true)

		return
	}

	defer root.Close()

	var workers sync.WaitGroup

	workers.Go(func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		err := windows.SetThreadToken(nil, user.token)
		if err != nil {
			user.failed.Store(true)

			return
		}

		defer revert()
		user.log.run(root)
	})

	user.log.send(event{message: "monitor started"})

	// This separate goroutine runs with the process token, outside impersonation.
	trayDone := make(chan struct{})

	go func() {
		defer close(trayDone)

		superviseTray(user.stop, user.serveTray, func(err error) {
			user.log.send(event{message: "tray unavailable; retrying", err: err})
		})
	}()

	user.watch(root)
	<-trayDone

	user.log.send(event{message: "monitor stopped"})

	close(user.log.events)
	workers.Wait()
}

func (user *profile) watch(root *os.Root) {
	path, err := windows.UTF16PtrFromString(filepath.Join(user.path, configName))
	if err != nil {
		user.failed.Store(true)

		return
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	var (
		file      configFile
		previous  windows.Win32FileAttributeData
		attrs     windows.Win32FileAttributeData
		lastError string
	)

	for {
		err = windows.GetFileAttributesEx(path, windows.GetFileExInfoStandard, (*byte)(unsafe.Pointer(&attrs)))
		modified := attrs.LastWriteTime != previous.LastWriteTime || attrs.CreationTime != previous.CreationTime
		resized := attrs.FileSizeLow != previous.FileSizeLow || attrs.FileSizeHigh != previous.FileSizeHigh

		if err != nil && file.initialized {
			user.config.Store(nil)
			file.retry = true

			if lastError != "unavailable" {
				lastError = "unavailable"
				user.log.send(event{message: "monitor paused: config unavailable", err: err})
			}
		} else if !file.initialized || file.retry || modified || resized {
			previous = attrs

			var changed bool

			readErr := errConfigSize

			if attrs.FileSizeHigh == 0 && attrs.FileSizeLow <= maxConfigBytes {
				changed, readErr = file.reload(root)
			} else {
				file.initialized = true
				file.retry = false
			}

			switch {
			case readErr != nil:
				user.config.Store(nil)

				message := readErr.Error()
				if message != lastError {
					lastError = message
					user.log.send(event{message: "monitor paused: invalid config", err: readErr})
				}
			case changed || user.config.Load() == nil:
				lastError = ""

				user.log.limit.Store(file.config.LogSizeMiB * mib)
				user.config.Store(new(file.config))
				user.log.send(event{message: "configuration loaded"})
			}
		}

		select {
		case <-user.stop:
			return
		case <-ticker.C:
		}
	}
}

func openProfile(service bool) (*profile, error) {
	var token windows.Token

	if service {
		session := windows.WTSGetActiveConsoleSessionId()
		if session == noSession || session == 0 {
			return nil, errChanged
		}

		if !consoleToken(session, &token) {
			return nil, errChanged
		}
	} else {
		err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &token)
		if err != nil {
			return nil, err
		}
	}

	defer token.Close()

	owner, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}

	sid := owner.User.Sid
	if sid == nil || !sid.IsValid() || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinLocalServiceSid) || sid.IsWellKnown(windows.WinNetworkServiceSid) {
		return nil, errUnverified
	}

	user := &profile{service: service, sid: sid, stop: make(chan struct{})}

	var returned uint32

	err = windows.GetTokenInformation(token, windows.TokenSessionId, (*byte)(unsafe.Pointer(&user.session)), 4, &returned)
	if err != nil || user.session == 0 || user.session == noSession || service && user.session != windows.WTSGetActiveConsoleSessionId() {
		return nil, errChanged
	}

	user.path, err = token.GetUserProfileDirectory()
	if err != nil {
		return nil, err
	}

	err = windows.DuplicateTokenEx(token, windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE|windows.TOKEN_DUPLICATE, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &user.token)
	if err != nil {
		return nil, err
	}

	user.log.console = !service
	user.log.events = make(chan event, 64)
	user.log.alerts = make(chan tray.Update, 8)
	user.log.limit.Store(5 * mib)

	return user, nil
}

func revert() {
	err := windows.RevertToSelf()
	if err != nil {
		// Never return an impersonating OS thread to the scheduler.
		os.Exit(1)
	}
}
