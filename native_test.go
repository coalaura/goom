package main

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNativeAllocations(t *testing.T) {
	system, err := newNative(false)
	if err != nil {
		t.Fatal(err)
	}

	var token windows.Token

	err = windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token)
	if err != nil {
		t.Fatal(err)
	}

	defer token.Close()

	owner, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}

	user := &profile{sid: owner.User.Sid}

	err = windows.GetTokenInformation(token, windows.TokenSessionId, (*byte)(unsafe.Pointer(&user.session)), 4, &system.returned)
	if err != nil {
		t.Fatal(err)
	}

	system.user = user

	// Only query the test process. No termination rights or action path.
	pid := system.self
	system.self = 0

	buffer := make([]process, 0, maxProcs)
	config := defaults(t)

	allocs := testing.AllocsPerRun(25, func() {
		entries, ok := system.snapshot(buffer, 0)
		if !ok || !system.sample().valid() {
			t.Fatal("invalid native sample")
		}

		for index := range entries {
			proc := &entries[index]
			if proc.pid != pid {
				continue
			}

			if proc.private == 0 || !system.eligible(proc, &config) {
				t.Fatal("could not verify test process")
			}

			proc.created++

			if system.eligible(proc, &config) {
				t.Fatal("accepted stale process identity")
			}

			return
		}

		t.Fatal("test process absent from snapshot")
	})

	if allocs != 0 {
		t.Fatalf("%v allocations per native sample", allocs)
	}
}

func TestLongImageName(t *testing.T) {
	system := new(native)
	config := Config{Exclude: []string{"\u00e4pp"}}

	path, err := windows.UTF16FromString(strings.Repeat(`folder\`, 50) + strings.Repeat("a", 240) + "\u00c4pp.exe")
	if err != nil {
		t.Fatal(err)
	}

	name := baseName(path[:len(path)-1])
	if !system.allowed(name, &Config{}) || system.allowed(name, &config) || system.allowed([]uint16{0xd800}, &config) {
		t.Fatal("incorrect Unicode image verification")
	}
}

func TestLogBackpressure(t *testing.T) {
	log := logger{events: make(chan event, 1)}
	log.send(event{message: "first"})

	allocs := testing.AllocsPerRun(1000, func() {
		log.send(event{message: "overflow"})
	})

	if allocs != 0 || log.dropped.Load() == 0 || (<-log.events).message != "first" {
		t.Fatalf("queue did not drop without allocating: %v allocations", allocs)
	}
}

func TestLogRotation(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	defer root.Close()

	log := logger{events: make(chan event, 3)}
	log.limit.Store(256)

	log.send(event{message: "first"})
	log.send(event{message: strings.Repeat("second", 500)})
	log.send(event{message: "third"})

	close(log.events)

	log.run(root)

	previous, err := root.ReadFile(logName + ".1")
	if err != nil || !strings.Contains(string(previous), strings.Repeat("second", 500)) {
		t.Fatalf("missing or truncated event after rotation: %v", err)
	}

	current, err := root.ReadFile(logName)
	if err != nil || !strings.Contains(string(current), "third") {
		t.Fatalf("missing latest event: %v", err)
	}
}

func TestSessionChangeInvalidatesState(t *testing.T) {
	user := &profile{stop: make(chan struct{})}
	config := defaults(t)

	run := &runner{native: &native{user: user}, monitor: newMonitor(), config: &config, changes: new(atomic.Uint64)}
	run.monitor.current = append(run.monitor.current, process{pid: 123, eligible: true})
	run.monitor.pressure = 3
	run.monitor.recoverUntil = time.Now().Add(time.Minute)

	run.detach()

	if run.user != nil || run.config != nil || run.monitor.pressure != 0 || !run.monitor.recoverUntil.IsZero() || len(run.monitor.current) != 0 {
		t.Fatal("previous user's state survived detachment")
	}

	select {
	case <-user.stop:
	default:
		t.Fatal("previous user's workers not stopped")
	}
}
