//go:build legacy

package main

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestLegacyCriticalQuery(t *testing.T) {
	// Exercise the NT path even on CI hosts with IsProcessCritical.
	system := &native{queryAccess: windows.PROCESS_QUERY_INFORMATION}

	handle, err := windows.OpenProcess(system.queryAccess, false, windows.GetCurrentProcessId())
	if err != nil {
		t.Fatal(err)
	}

	defer windows.CloseHandle(handle)

	if !system.nonCritical(handle) {
		t.Fatalf("could not verify test process: critical=%d, returned=%d", system.critical, system.returned)
	}

	if system.nonCritical(0) {
		t.Fatal("accepted failed query after successful verification")
	}
}

func TestSuspendedTray(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}

	cases := []bool{true, false}

	for _, assign := range cases {
		var child trayChild

		defer child.close()

		if assign {
			child.job, err = windows.CreateJobObject(nil, nil)
			if err != nil {
				t.Fatal(err)
			}
		}

		// Run an empty test suite instead of launching the real tray.
		command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{path, "-test.run=^$"}))
		if err != nil {
			t.Fatal(err)
		}

		err = child.startSuspended(&profile{}, app, command)
		if child.process.Process == 0 || (err == nil) != assign {
			t.Fatalf("unexpected start result with job=%v: %v", assign, err)
		}

		state, err := windows.WaitForSingleObject(child.process.Process, 10000)
		if err != nil || state != windows.WAIT_OBJECT_0 {
			t.Fatalf("child left suspended: %v, %v", state, err)
		}

		var code uint32

		err = windows.GetExitCodeProcess(child.process.Process, &code)
		if err != nil || (code == 0) != assign {
			t.Fatalf("unexpected exit with job=%v: %d, %v", assign, code, err)
		}
	}
}
