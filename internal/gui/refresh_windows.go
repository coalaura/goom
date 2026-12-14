package gui

import (
	"errors"
	"os"
	"time"
	"unsafe"

	"goom/internal/desktop"
	"goom/internal/tray"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type snapshot struct {
	state
	lines []activityRow
}

type source struct {
	service    *uint16
	path       string
	name       *uint16
	attributes windows.Win32FileAttributeData
	activity   activity
	commit     func() (uint64, uint64)
}

func (source *source) status() serviceState {
	state, err := queryService(source.service)

	switch {
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return serviceState{title: "Service not installed", detail: "Install goom to monitor memory when Windows starts.", action: install}
	case err != nil:
		return serviceState{title: "Service unavailable", detail: err.Error()}
	}

	switch state {
	case windows.SERVICE_RUNNING, windows.SERVICE_PAUSED:
		detail := tray.ServiceStatus()
		status := serviceState{title: "Service running", detail: detail, action: pause, uninstall: true}

		if state == windows.SERVICE_PAUSED {
			status.title = "Service paused"
			status.action = resume
			status.detail = "Memory monitoring is suspended."
		}

		switch detail {
		case "":
			status.waiting = true
			status.detail = "Waiting for the tray to connect in this session."
		case "Monitoring":
			if state == windows.SERVICE_RUNNING {
				status.detail = ""
			}
		}

		return status
	case windows.SERVICE_STOPPED:
		return serviceState{title: "Service stopped", detail: "Start the service to monitor memory.", action: start, uninstall: true}
	default:
		return serviceState{title: "Updating service...", detail: "Waiting for Windows."}
	}
}

func (source *source) changes() ([]activityRow, error) {
	var attributes windows.Win32FileAttributeData

	err := windows.GetFileAttributesEx(source.name, windows.GetFileExInfoStandard, (*byte)(unsafe.Pointer(&attributes)))
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		source.activity.previous = nil
		source.attributes = windows.Win32FileAttributeData{}

		return nil, nil
	}

	if err != nil || attributes == source.attributes {
		return nil, err
	}

	// Let the logger rename the file for rotation even during a read.
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)

	handle, err := windows.CreateFile(source.name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}

	file := os.NewFile(uintptr(handle), source.path)
	defer file.Close()

	lines, err := source.activity.read(file)
	if err == nil {
		source.attributes = attributes
	}

	return lines, err
}

// Poll outside the event loop. Keep at most one unread snapshot and only
// wake Gio when the visible state changes or there are new log records.
func (source *source) watch(window uintptr, invalidate func(), results chan<- snapshot, done <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	var previous state

	for {
		minimized, _, _ := isIconic.Call(window)
		if minimized == 0 && len(results) == 0 {
			lines, err := source.changes()

			current := state{service: source.status(), muted: desktop.Muted(), logError: err != nil, dark: darkMode()}
			if current.service.detail == "" {
				current.memory = usage(source.commit())
			}

			if current != previous || len(lines) > 0 {
				previous = current
				results <- snapshot{state: current, lines: lines}
				invalidate()
			}
		}

		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}

func darkMode() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}

	defer key.Close()

	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

func queryService(name *uint16) (uint32, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}

	defer windows.CloseServiceHandle(manager)

	service, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}

	defer windows.CloseServiceHandle(service)

	var status windows.SERVICE_STATUS

	err = windows.QueryServiceStatus(service, &status)
	return status.CurrentState, err
}
