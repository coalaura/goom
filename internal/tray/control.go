package tray

import (
	"unsafe"

	"goom/internal/desktop"

	"golang.org/x/sys/windows"
)

const (
	trayClass        = "GoomTray"
	wmControl        = 0x8002
	queryStatus      = 3
	reloadPreference = 4
)

var (
	findWindow  = user32.NewProc("FindWindowW")
	sendTimeout = user32.NewProc("SendMessageTimeoutW")
)

// Only scalar, non-privileged commands cross the desktop boundary. The service
// still accepts pause/resume solely from its own verified tray process.
func (ui *tray) control(command uintptr) uintptr {
	switch command {
	case queryStatus:
		return uintptr(ui.status)
	case reloadPreference:
		ui.muted = desktop.Muted()
		ui.show()
	case uintptr(Pause), uintptr(Resume):
		if ui.status&Service == 0 {
			return 0
		}

		err := ui.sendRequest(byte(command))
		if err != nil {
			return 0
		}
	default:
		return 0
	}

	return 1
}

func ServiceStatus() string {
	status := uint32(request(queryStatus))
	if status&Service == 0 {
		return ""
	}

	return statusText(status)
}

func SetPaused(paused bool) error {
	command := Resume

	if paused {
		command = Pause
	}

	if request(uintptr(command)) == 0 {
		return windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL
	}

	return nil
}

func SetMuted(muted bool) error {
	err := desktop.SetMuted(muted)
	if err == nil {
		request(reloadPreference)
	}

	return err
}

func request(command uintptr) uintptr {
	class, _ := windows.UTF16PtrFromString(trayClass)

	window, _, _ := findWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	if window == 0 {
		return 0
	}

	var result uintptr

	sendTimeout.Call(window, wmControl, command, 0, 2, 150, uintptr(unsafe.Pointer(&result)))

	return result
}
