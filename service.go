package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	serviceName    = "GoomService"
	serviceDisplay = "GOOM Memory Monitor"
	serviceACL     = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)"
)

type handler struct {
	dry bool
}

type serviceControls struct {
	pause chan bool
	tray  chan trayRequest
}

type trayRequest struct {
	user   *profile
	paused bool
}

func (service handler) Execute(_ []string, requests <-chan svc.ChangeRequest, updates chan<- svc.Status) (bool, uint32) {
	updates <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var changes atomic.Uint64

	result := make(chan error, 1)
	controls := serviceControls{pause: make(chan bool), tray: make(chan trayRequest)}

	go func() {
		result <- watch(ctx, &changes, controls, service.dry)
	}()

	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptSessionChange | svc.AcceptPauseAndContinue}
	updates <- status

	for {
		var paused bool

		select {
		case err := <-result:
			if err != nil {
				return true, 1
			}

			return false, 0
		case request := <-controls.tray:
			// A session switch can race a command from the outgoing tray.
			select {
			case <-request.user.stop:
				continue
			default:
			}

			if request.user.session != windows.WTSGetActiveConsoleSessionId() {
				continue
			}

			paused = request.paused
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				updates <- status

				continue
			case svc.SessionChange:
				changes.Add(1)

				continue
			case svc.Pause, svc.Continue:
				paused = request.Cmd == svc.Pause
			case svc.Stop, svc.Shutdown:
				updates <- svc.Status{State: svc.StopPending, WaitHint: 10000}
				cancel()

				select {
				case <-result:
					return false, 0
				case <-time.After(10 * time.Second):
					return true, 2
				}
			default:
				continue
			}
		}

		// Synchronize both control paths with sampling before reporting to Windows.
		select {
		case controls.pause <- paused:
		case <-result:
			return true, 1
		}

		status.State = svc.Running

		if paused {
			status.State = svc.Paused
		}

		updates <- status
	}
}

func manage(action string) error {
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}

	defer manager.Disconnect()

	if action == "--start" {
		name, _ := windows.UTF16PtrFromString(serviceName)

		handle, err := windows.OpenService(manager.Handle, name, windows.SERVICE_START)
		if err != nil {
			return err
		}

		defer windows.CloseServiceHandle(handle)

		return windows.StartService(handle, 0, nil)
	}

	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return err
	}

	dir := filepath.Join(base, "GOOM")
	path := filepath.Join(dir, "goom.exe")

	service, err := manager.OpenService(serviceName)
	if err != nil && (action != "--install" || !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST)) {
		return err
	}

	var config mgr.Config

	if service != nil {
		defer service.Close()

		config, err = service.Config()
		if err != nil {
			return err
		}

		if action == "--restart" && config.BinaryPathName != syscall.EscapeArg(path) {
			return errors.New("run --install to migrate the legacy service first")
		}

		err = stopService(service)
		if err != nil {
			return err
		}
	}

	if action == "--uninstall" {
		err = service.Delete()
		if err != nil || config.BinaryPathName != syscall.EscapeArg(path) {
			return err
		}

		err = secureDirectory(dir, false)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		if err != nil {
			return err
		}

		executable, err := os.Executable()
		if err != nil {
			return err
		}

		if strings.EqualFold(executable, path) {
			return removeRunningCopy(dir, path)
		}

		err = os.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}

		return os.Remove(dir)
	}

	err = secureDirectory(dir, action == "--install")
	if err != nil {
		return err
	}

	if action == "--install" {
		err = copyExecutable(path)
		if err != nil {
			return err
		}

		config.StartType = mgr.StartAutomatic
		config.DisplayName = serviceDisplay
		config.ServiceStartName = "LocalSystem"

		if service == nil {
			service, err = manager.CreateService(serviceName, path, config)
			if err != nil {
				return err
			}

			defer service.Close()
		} else {
			config.BinaryPathName = syscall.EscapeArg(path)

			err = service.UpdateConfig(config)
			if err != nil {
				return err
			}
		}
	}

	return service.Start()
}

// Windows locks the running uninstaller. Retire it under a unique name so a
// reinstall before the next reboot cannot be deleted by the pending cleanup.
func removeRunningCopy(dir, path string) error {
	retired := filepath.Join(dir, "goom-"+rand.Text()+".tmp")

	err := os.Rename(path, retired)
	if err != nil {
		return err
	}

	targets := []string{retired, dir}

	for _, target := range targets {
		name, err := windows.UTF16PtrFromString(target)
		if err != nil {
			return err
		}

		err = windows.MoveFileEx(name, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
		if err != nil {
			return err
		}
	}

	return nil
}

func stopService(service *mgr.Service) error {
	status, err := service.Query()
	if err != nil || status.State == svc.Stopped {
		return err
	}

	if status.State != svc.StopPending {
		_, err = service.Control(svc.Stop)
		if err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return err
		}
	}

	deadline := time.Now().Add(20 * time.Second)

	for time.Now().Before(deadline) {
		status, err = service.Query()
		if err != nil || status.State == svc.Stopped {
			return err
		}

		time.Sleep(200 * time.Millisecond)
	}

	return errors.New("service did not stop within 20 seconds")
}

func secureDirectory(dir string, create bool) error {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}

	descriptor, err := windows.SecurityDescriptorFromString(serviceACL)
	if err != nil {
		return err
	}

	if create {
		attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
		attributes.Length = uint32(unsafe.Sizeof(attributes))

		err = windows.CreateDirectory(path, &attributes)
		if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return err
		}
	}

	flags, err := windows.GetFileAttributes(path)
	if err != nil {
		return err
	}

	if flags&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || flags&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fmt.Errorf("invalid service directory: %s", dir)
	}

	actual, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}

	expected := descriptor.String()
	if expected == "" || actual.String() != expected {
		return fmt.Errorf("unexpected owner or permissions on %s", dir)
	}

	return nil
}

func copyExecutable(path string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}

	source, err := os.Open(executable)
	if err != nil {
		return err
	}

	defer source.Close()

	file, err := os.CreateTemp(filepath.Dir(path), "goom-*.tmp")
	if err != nil {
		return err
	}

	defer os.Remove(file.Name())

	_, err = io.Copy(file, source)
	closeErr := file.Close()

	if err != nil {
		return err
	}

	if closeErr != nil {
		return closeErr
	}

	return os.Rename(file.Name(), path)
}
