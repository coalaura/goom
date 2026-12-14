package tray

import (
	"unsafe"

	"goom/internal/desktop"

	"golang.org/x/sys/windows"
)

const (
	menuLogs = iota + 1
	menuMute
	menuPause
	menuResume
	menuUninstall

	mfSeparator      = 0x0800
	tpmReturnCommand = 0x0100
	tpmRightButton   = 0x0002
)

var (
	createMenu    = user32.NewProc("CreatePopupMenu")
	destroyMenu   = user32.NewProc("DestroyMenu")
	appendMenu    = user32.NewProc("AppendMenuW")
	trackMenu     = user32.NewProc("TrackPopupMenu")
	getCursorPos  = user32.NewProc("GetCursorPos")
	setForeground = user32.NewProc("SetForegroundWindow")
	postMessage   = user32.NewProc("PostMessageW")
)

func (ui *tray) menu() {
	menu, _, err := createMenu.Call()
	if menu == 0 {
		desktop.ShowError(ui.icon.window, err)

		return
	}

	defer destroyMenu.Call(menu)

	add := func(command uintptr, label string) {
		text, _ := windows.UTF16PtrFromString(label)
		appendMenu.Call(menu, 0, command, uintptr(unsafe.Pointer(text)))
	}

	add(menuLogs, "Open Logs")

	if ui.muted {
		add(menuMute, "Enable Notifications")
	} else {
		add(menuMute, "Mute Notifications")
	}

	if ui.status&Service != 0 {
		appendMenu.Call(menu, mfSeparator, 0, 0)

		if ui.status&^Service == ServicePaused {
			add(menuResume, "Resume Service")
		} else {
			add(menuPause, "Pause Service")
		}

		add(menuUninstall, "Uninstall && Quit...")
	}

	var point [2]int32

	getCursorPos.Call(uintptr(unsafe.Pointer(&point)))
	window := ui.icon.window
	setForeground.Call(window)
	command, _, _ := trackMenu.Call(menu, tpmReturnCommand|tpmRightButton, uintptr(point[0]), uintptr(point[1]), 0, window, 0)
	postMessage.Call(window, 0, 0, 0) // WM_NULL dismisses the menu on outside clicks.

	switch command {
	case menuLogs:
		err = desktop.OpenLogs()
	case menuMute:
		err = desktop.SetMuted(!ui.muted)
		if err == nil {
			ui.muted = !ui.muted
			ui.show()
		}
	case menuPause:
		err = ui.sendRequest(Pause)
	case menuResume:
		err = ui.sendRequest(Resume)
	case menuUninstall:
		err = desktop.Manage(window, "--uninstall")
	default:
		return
	}

	desktop.ShowError(window, err)
}

func (ui *tray) sendRequest(command byte) error {
	var written uint32

	err := windows.WriteFile(ui.pipe, []byte{command}, &written, nil)
	if err != nil {
		return err
	}

	if written != 1 {
		return windows.ERROR_BUSY
	}

	return nil
}
