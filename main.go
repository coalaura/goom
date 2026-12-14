package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"sync/atomic"

	"goom/internal/desktop"
	"goom/internal/gui"
	"goom/internal/tray"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

var Version = "dev"

func main() {
	debug.SetMemoryLimit(32 << 20)

	err := execute(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "goom:", err)
		os.Exit(1)
	}
}

func execute(args []string) error {
	if len(args) == 2 && args[0] == "--tray" {
		return tray.Run(args[1])
	}

	if len(args) == 2 && args[0] == "--desktop-action" {
		switch args[1] {
		case "--install", "--uninstall", "--start":
			err := manage(args[1])
			desktop.ShowError(0, err)

			return err
		}
	}

	var dry bool

	if len(args) > 0 {
		attachConsole()

		if len(args) != 1 {
			return errors.New("expected one option; see --help")
		}

		switch args[0] {
		case "--version":
			fmt.Println(Version)

			return nil
		case "--help", "-h":
			fmt.Println("goom.exe [--console | --dry-run | --install | --uninstall | --restart | --version]")

			return nil
		case "--install", "--uninstall", "--restart":
			return manage(args[0])
		case "--console", "--dry-run":
			dry = args[0] == "--dry-run"
		default:
			return errors.New("unknown option; see --help")
		}
	}

	service, err := svc.IsWindowsService()
	if err != nil {
		return err
	}

	if service {
		return svc.Run(serviceName, handler{dry: dry})
	}

	if len(args) == 0 {
		var stats performanceInfo

		err = gui.Run(serviceName, Version, func() (uint64, uint64) {
			sample := stats.sample()
			return sample.used, sample.limit
		})

		desktop.ShowError(0, err)

		return err
	}

	// AttachConsole resets the process's console handlers, including Go's.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	control := windows.NewCallback(func(event uintptr) uintptr {
		if event != windows.CTRL_C_EVENT && event != windows.CTRL_BREAK_EVENT {
			return 0
		}

		cancel()

		return 1
	})

	setHandler := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

	registered, _, err := setHandler.Call(control, 1)
	if registered == 0 {
		return err
	}

	defer setHandler.Call(control, 0)

	return watch(ctx, new(atomic.Uint64), serviceControls{}, dry)
}

// Windows GUI binaries start without a console. Keep redirected handles intact.
func attachConsole() {
	attached, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole").Call(0xffffffff)
	if attached == 0 {
		return
	}

	os.Stdout = consoleOutput(os.Stdout, windows.STD_OUTPUT_HANDLE)
	os.Stderr = consoleOutput(os.Stderr, windows.STD_ERROR_HANDLE)
}

func consoleOutput(file *os.File, kind uint32) *os.File {
	if file != nil && file.Fd() != 0 && file.Fd() != ^uintptr(0) {
		return file
	}

	handle, err := windows.GetStdHandle(kind)
	if err != nil {
		return file
	}

	return os.NewFile(uintptr(handle), "CONOUT$")
}
