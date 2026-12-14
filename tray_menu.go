package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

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
	idYes            = 6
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
		showTrayError(ui.icon.window, err)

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

	if ui.status&statusService != 0 {
		appendMenu.Call(menu, mfSeparator, 0, 0)

		if ui.status&^statusService == statusServicePaused {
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
		err = openLogs()
	case menuMute:
		ui.muted = !ui.muted
		ui.show()

		return
	case menuPause:
		err = ui.sendRequest(trayPause)
	case menuResume:
		err = ui.sendRequest(trayResume)
	case menuUninstall:
		message, _ := windows.UTF16PtrFromString("Stop and uninstall the goom service? Your settings and logs will be kept.")
		caption, _ := windows.UTF16PtrFromString("Uninstall goom")

		answer, _ := windows.MessageBox(windows.HWND(window), message, caption, windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2)
		if answer != idYes {
			return
		}

		err = requestUninstall(window)
	default:
		return
	}

	if err != nil && !errors.Is(err, windows.ERROR_CANCELLED) {
		showTrayError(window, err)
	}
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

func openLogs() error {
	profile, err := windows.GetCurrentProcessToken().GetUserProfileDirectory()
	if err != nil {
		return err
	}

	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}

	editor, err := windows.UTF16PtrFromString(filepath.Join(system, "notepad.exe"))
	if err != nil {
		return err
	}

	log, err := windows.UTF16PtrFromString(syscall.EscapeArg(filepath.Join(profile, logName)))
	if err != nil {
		return err
	}

	return windows.ShellExecute(0, nil, editor, log, nil, windows.SW_SHOWNORMAL)
}

func requestUninstall(window uintptr) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}

	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}

	verb, _ := windows.UTF16PtrFromString("runas")
	args, _ := windows.UTF16PtrFromString("--tray-action --uninstall")

	return windows.ShellExecute(windows.Handle(window), verb, app, args, nil, windows.SW_HIDE)
}

func showTrayError(window uintptr, err error) {
	caption, _ := windows.UTF16PtrFromString("goom")
	message, _ := windows.UTF16PtrFromString(err.Error())
	_, _ = windows.MessageBox(windows.HWND(window), message, caption, windows.MB_ICONERROR)
}
