package main

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestTrayPipeShutdown(t *testing.T) {
	key := rand.Text()

	server, err := newTrayPipe(windows.GetCurrentProcessToken(), key)
	if err != nil {
		t.Fatal(err)
	}

	child := trayChild{pipe: server}
	defer child.close()

	client, err := openTrayPipe(key)
	if err != nil {
		t.Fatal(err)
	}

	defer windows.CloseHandle(client)

	err = windows.ConnectNamedPipe(server, nil)
	if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		t.Fatal(err)
	}

	var written uint32

	message := trayUpdate{Status: statusService | statusWatching, PID: 123, Notice: noticeConfirmed}
	view := tray{pipe: client, visible: true, muted: true, status: message.Status}

	if !view.poll() {
		t.Fatal("an idle pipe should keep the tray alive")
	}

	err = windows.WriteFile(server, message.bytes(), &written, nil)
	if err != nil {
		t.Fatal(err)
	}

	if !view.poll() || view.update != message {
		t.Fatal("tray did not receive the monitor's update")
	}

	child.close()
	child.pipe = 0

	if view.poll() {
		t.Fatal("tray kept running after the monitor closed the pipe")
	}
}

func TestTrayAlertBurst(t *testing.T) {
	log := logger{alerts: make(chan trayUpdate, 8), events: make(chan event, 1)}

	entry := event{notice: noticeDryRun, pid: 123, private: 640 * mib}
	copyText(entry.name[:], "test.exe")
	log.send(entry)

	for range 16 {
		log.send(event{notice: noticeGrowth})
	}

	alert := log.nextAlert()
	title, body := alert.popup()

	if !strings.Contains(title, "Dry run") || !strings.Contains(body, "PID 123, 640 MiB") || !strings.Contains(body, "test.exe") {
		t.Fatalf("expected the dry run to take priority, got %q: %q", title, body)
	}

	if log.nextAlert().Notice != 0 {
		t.Fatal("burst should produce a single popup")
	}
}

func TestServicePauseKeepsProfile(t *testing.T) {
	user := &profile{stop: make(chan struct{})}
	user.config.Store(new(Config))

	now := time.Now()
	run := runner{native: &native{user: user}, monitor: newMonitor(), paused: true, nextCheck: now.Add(time.Second), changes: new(atomic.Uint64)}

	err := run.poll(context.Background(), now)
	if err != nil || user.status.Load() != statusServicePaused || run.user != user || !run.monitor.lastSample.IsZero() {
		t.Fatalf("pause should keep the tray attached without sampling: %v", err)
	}

	user.config.Store(nil)
	run.paused = false

	err = run.poll(context.Background(), now)
	if err != nil || user.status.Load() != statusPaused {
		t.Fatalf("resume should still respect a missing configuration: %v", err)
	}
}
