package gui

import (
	"unsafe"

	"goom/internal/desktop"
	"goom/internal/tray"

	"gioui.org/app"
	"gioui.org/op"
	"golang.org/x/sys/windows"
)

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	isIconic     = user32.NewProc("IsIconic")
	setAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

func Run(service, version string, commit func() (uint64, uint64)) error {
	if activateDashboard() {
		return nil
	}

	path, err := desktop.LogPath()
	if err != nil {
		return err
	}

	feed := source{path: path, commit: commit}

	feed.name, err = windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}

	feed.service, err = windows.UTF16PtrFromString(service)
	if err != nil {
		return err
	}

	view, err := newDashboard(version)
	if err != nil {
		return err
	}

	view.dark = darkMode()
	results := make(chan snapshot, 1)

	done := make(chan struct{})
	defer close(done)

	var (
		window     app.Window
		operations op.Ops
		handle     uintptr
	)

	window.Option(app.Title("goom"), app.Size(792, 598), app.MinSize(380, 508))

	for {
		event := window.Event()

		switch event := event.(type) {
		case app.DestroyEvent:
			return event.Err
		case app.Win32ViewEvent:
			if event.HWND != 0 && handle == 0 {
				handle = event.HWND
				titleTheme(handle, view.dark)
				go feed.watch(handle, window.Invalidate, results, done)
			}
		case app.FrameEvent:
			select {
			case update := <-results:
				if view.dark != update.dark {
					titleTheme(handle, update.dark)
				}

				view.apply(update.state, update.lines)
			default:
			}

			command := view.layout(app.NewContext(&operations, event))
			event.Frame(&operations)

			if command != none {
				window.Run(func() {
					err := execute(handle, command, view.muted)
					desktop.ShowError(handle, err)

					if err == nil && command == notifications {
						view.muted = !view.muted
						window.Invalidate()
					}
				})
			}
		}
	}
}

func execute(window uintptr, command action, muted bool) error {
	switch command {
	case pause, resume:
		return tray.SetPaused(command == pause)
	case notifications:
		return tray.SetMuted(!muted)
	case logs:
		return desktop.OpenLogs()
	case install:
		return desktop.Manage(window, "--install")
	case start:
		return desktop.Manage(window, "--start")
	case uninstall:
		return desktop.Manage(window, "--uninstall")
	}

	return nil
}

func activateDashboard() bool {
	class, _ := windows.UTF16PtrFromString(app.ID)

	window, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), 0)
	if window == 0 {
		return false
	}

	minimized, _, _ := isIconic.Call(window)
	if minimized != 0 {
		user32.NewProc("ShowWindow").Call(window, windows.SW_RESTORE)
	}

	user32.NewProc("SetForegroundWindow").Call(window)

	return true
}

func titleTheme(window uintptr, dark bool) {
	var enabled uint32

	if dark {
		enabled = 1
	}

	result, _, _ := setAttribute.Call(window, 20, uintptr(unsafe.Pointer(&enabled)), unsafe.Sizeof(enabled))
	if result != 0 {
		setAttribute.Call(window, 19, uintptr(unsafe.Pointer(&enabled)), unsafe.Sizeof(enabled))
	}
}
