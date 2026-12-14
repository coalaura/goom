// Package desktop contains actions shared by the two interactive processes.
package desktop

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	LogName     = "goom.log"
	preferences = `Software\goom`
)

func Muted() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, preferences, registry.QUERY_VALUE)
	if err != nil {
		return false
	}

	defer key.Close()

	value, _, _ := key.GetIntegerValue("Muted")
	return value != 0
}

func SetMuted(muted bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, preferences, registry.SET_VALUE)
	if err != nil {
		return err
	}

	defer key.Close()

	var value uint32

	if muted {
		value = 1
	}

	return key.SetDWordValue("Muted", value)
}

func LogPath() (string, error) {
	// The process token pseudo-handle requires Windows 8.
	var token windows.Token

	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token)
	if err != nil {
		return "", err
	}

	defer token.Close()

	profile, err := token.GetUserProfileDirectory()
	if err != nil {
		return "", err
	}

	return filepath.Join(profile, LogName), nil
}

func OpenLogs() error {
	path, err := LogPath()
	if err != nil {
		return err
	}

	logFile, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}

	return windows.ShellExecute(0, nil, logFile, nil, nil, windows.SW_SHOWNORMAL)
}

func OpenDashboard() error {
	path, err := os.Executable()
	if err != nil {
		return err
	}

	app, _ := windows.UTF16PtrFromString(path)
	return windows.ShellExecute(0, nil, app, nil, nil, windows.SW_SHOWNORMAL)
}

func Manage(window uintptr, action string) error {
	if action == "--uninstall" {
		message, _ := windows.UTF16PtrFromString("Stop and uninstall the goom service? Your settings and logs will be kept.")
		caption, _ := windows.UTF16PtrFromString("Uninstall goom")

		answer, err := windows.MessageBox(windows.HWND(window), message, caption, windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2)
		if answer != 6 {
			return err
		}
	}

	path, err := os.Executable()
	if err != nil {
		return err
	}

	app, _ := windows.UTF16PtrFromString(path)
	verb, _ := windows.UTF16PtrFromString("runas")
	args, _ := windows.UTF16PtrFromString("--desktop-action " + action)

	return windows.ShellExecute(windows.Handle(window), verb, app, args, nil, windows.SW_HIDE)
}

func ShowError(window uintptr, err error) {
	if err == nil || errors.Is(err, windows.ERROR_CANCELLED) {
		return
	}

	caption, _ := windows.UTF16PtrFromString("goom")
	message, _ := windows.UTF16PtrFromString(err.Error())

	_, _ = windows.MessageBox(windows.HWND(window), message, caption, windows.MB_ICONERROR)
}
