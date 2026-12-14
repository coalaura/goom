package tray

import (
	"errors"
	"runtime"
	"unsafe"

	"goom/internal/desktop"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy    = 0x0002
	wmTimer      = 0x0113
	wmClick      = 0x0202 // WM_LBUTTONUP
	wmRightClick = 0x0205 // WM_RBUTTONUP
	wmTray       = 0x8001
	iconCount    = 3

	nimAdd               = 0
	nimModify            = 1
	nimDelete            = 2
	nifMessage           = 1
	nifIcon              = 2
	nifTip               = 4
	nifInfo              = 16
	niifInfo             = 1
	niifWarning          = 2
	niifRespectQuietTime = 0x80
)

// Win32 WNDCLASSW, MSG and NOTIFYICONDATAW.
type windowClass struct {
	style                              uint32
	callback                           uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
}

type windowMessage struct {
	window         uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

type notifyIconData struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloonIcon         uintptr
}

type tray struct {
	pipe           windows.Handle
	taskbarCreated uintptr
	visible        bool
	muted          bool
	menuOpen       bool
	icons          [iconCount]uintptr
	status         uint32
	icon           notifyIconData
	update         Update
}

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	registerClass     = user32.NewProc("RegisterClassW")
	registerMessage   = user32.NewProc("RegisterWindowMessageW")
	createWindow      = user32.NewProc("CreateWindowExW")
	destroyWindow     = user32.NewProc("DestroyWindow")
	defaultWindowProc = user32.NewProc("DefWindowProcW")
	getMessage        = user32.NewProc("GetMessageW")
	dispatchMessage   = user32.NewProc("DispatchMessageW")
	postQuit          = user32.NewProc("PostQuitMessage")
	setTimer          = user32.NewProc("SetTimer")
	shellNotifyIcon   = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
)

func (ui *tray) windowProc(window, message, wparam, lparam uintptr) uintptr {
	switch message {
	case wmTimer:
		if !ui.poll() {
			destroyWindow.Call(window)
		}
	case wmControl:
		return ui.control(wparam)
	case wmTray:
		if lparam == wmClick {
			desktop.ShowError(window, desktop.OpenDashboard())
		} else if lparam == wmRightClick && !ui.menuOpen {
			ui.menuOpen = true
			ui.menu()
			ui.menuOpen = false
		}
	case ui.taskbarCreated:
		ui.visible = false
		ui.show()
	case wmDestroy:
		ui.notify(nimDelete)
		postQuit.Call(0)
	default:
		result, _, _ := defaultWindowProc.Call(window, message, wparam, lparam)

		return result
	}

	return 0
}

func (ui *tray) poll() bool {
	var read uint32

	err := windows.ReadFile(ui.pipe, ui.update.Bytes(), &read, nil)
	if errors.Is(err, windows.ERROR_NO_DATA) {
		if !ui.visible {
			ui.show()
		}

		return true
	}

	if err != nil || read != uint32(unsafe.Sizeof(ui.update)) {
		return false
	}

	if !ui.visible || ui.status != ui.update.Status {
		ui.status = ui.update.Status
		ui.show()
	}

	if ui.visible && !ui.muted && ui.update.Notice != 0 {
		title, body := ui.update.popup()
		if title != "" {
			ui.icon.flags = nifInfo
			ui.icon.infoFlags = niifWarning | niifRespectQuietTime

			if ui.update.Notice == Confirmed || ui.update.Notice == DryRun {
				ui.icon.infoFlags = niifInfo | niifRespectQuietTime
			}

			copyText(ui.icon.title[:], title)
			copyText(ui.icon.info[:], body)

			ui.notify(nimModify)
		}
	}

	return true
}

func (ui *tray) show() {
	tip := "goom: " + statusText(ui.status)

	if ui.muted {
		tip += "\nNotifications muted"
	}

	copyText(ui.icon.tip[:], tip)

	ui.icon.icon = ui.statusIcon()
	ui.icon.flags = nifMessage | nifIcon | nifTip
	ui.icon.callback = wmTray

	operation := uintptr(nimAdd)

	if ui.visible {
		operation = nimModify
	}

	ui.visible = ui.notify(operation)
}

func (ui *tray) notify(operation uintptr) bool {
	result, _, _ := shellNotifyIcon.Call(operation, uintptr(unsafe.Pointer(&ui.icon)))

	return result != 0
}

func openTrayPipe(key string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(PipePrefix + key)
	if err != nil {
		return 0, err
	}

	pipe, err := windows.CreateFile(name, Access, 0, nil, windows.OPEN_EXISTING, windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
	if err != nil {
		return 0, err
	}

	mode := uint32(windows.PIPE_READMODE_MESSAGE | windows.PIPE_NOWAIT)

	err = windows.SetNamedPipeHandleState(pipe, &mode, nil, nil)
	if err != nil {
		windows.CloseHandle(pipe)

		return 0, err
	}

	return pipe, nil
}

func (ui *tray) statusIcon() uintptr {
	switch ui.status &^ (statusDry | Service) {
	case statusWatching:
		return ui.icons[0]
	case statusPressure, statusInvalid:
		return ui.icons[2]
	default:
		return ui.icons[1]
	}
}

func Run(key string) error {
	pipe, err := openTrayPipe(key)
	if err != nil {
		return err
	}

	defer windows.CloseHandle(pipe)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ui := &tray{pipe: pipe, status: statusOffline, muted: desktop.Muted()}

	created, err := windows.UTF16PtrFromString("TaskbarCreated")
	if err != nil {
		return err
	}

	ui.taskbarCreated, _, err = registerMessage.Call(uintptr(unsafe.Pointer(created)))
	if ui.taskbarCreated == 0 {
		return err
	}

	var instance windows.Handle

	err = windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &instance)
	if err != nil {
		return err
	}

	className, err := windows.UTF16PtrFromString(trayClass)
	if err != nil {
		return err
	}

	class := windowClass{instance: uintptr(instance), name: className, callback: windows.NewCallback(ui.windowProc)}

	for index := range ui.icons {
		ui.icons[index], err = desktop.TrayIcon(class.instance, uintptr(index+1))
		if err != nil {
			return err
		}
	}

	atom, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return err
	}

	// An invisible top-level window receives Explorer's TaskbarCreated broadcast.
	window, _, err := createWindow.Call(0, atom, 0, 0, 0, 0, 0, 0, 0, 0, class.instance, 0)
	if window == 0 {
		return err
	}

	ui.icon.size = uint32(unsafe.Sizeof(ui.icon))
	ui.icon.window = window
	ui.icon.id = 1

	timer, _, err := setTimer.Call(window, 1, 500, 0)
	if timer == 0 {
		destroyWindow.Call(window)

		return err
	}

	ui.show()

	var message windowMessage

	for {
		result, _, err := getMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)

		switch int32(result) {
		case -1:
			destroyWindow.Call(window)

			return err
		case 0:
			return nil
		}

		dispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
	}
}

func copyText(buffer []uint16, text string) {
	encoded, _ := windows.UTF16FromString(text)
	count := copy(buffer[:len(buffer)-1], encoded)
	buffer[count] = 0
}
