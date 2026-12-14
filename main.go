package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"sync/atomic"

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
		return runTray(args[1])
	}

	if len(args) == 2 && args[0] == "--tray-action" {
		switch args[1] {
		case "--pause", "--resume", "--uninstall":
			err := manage(args[1])
			if err != nil {
				showTrayError(0, err)
			}

			return err
		}
	}

	var dry bool

	if len(args) > 0 {
		if len(args) != 1 {
			return errors.New("expected one option; see --help")
		}

		switch args[0] {
		case "--version":
			fmt.Println(Version)

			return nil
		case "--help", "-h":
			fmt.Println("goom.exe [--dry-run | --install | --uninstall | --restart | --version]")

			return nil
		case "--install", "--uninstall", "--restart":
			return manage(args[0])
		case "--dry-run":
			dry = true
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

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	return watch(ctx, new(atomic.Uint64), nil, dry)
}
