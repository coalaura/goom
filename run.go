package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"goom/internal/tray"

	"golang.org/x/sys/windows"
)

type runner struct {
	*native
	monitor    *Monitor
	workers    sync.WaitGroup
	changes    *atomic.Uint64
	tray       chan<- trayRequest
	generation uint64
	nextCheck  time.Time
	config     *Config
	dryRun     bool
	paused     bool
	broken     bool
}

func (run *runner) detach() {
	if run.user != nil {
		close(run.user.stop)
		run.user = nil
	}

	run.config = nil
	run.broken = false
	run.monitor.reset()
	run.monitor.recoverUntil = time.Time{}
}

func (run *runner) reconcile(now time.Time) error {
	generation := run.changes.Load()
	if run.generation != generation || run.user != nil && run.service && run.user.session != windows.WTSGetActiveConsoleSessionId() {
		run.detach()

		run.generation = generation
		run.nextCheck = now
	}

	if now.Before(run.nextCheck) {
		return nil
	}

	run.nextCheck = now.Add(time.Second)
	if run.user != nil {
		if !run.user.failed.Load() && run.stillActive() {
			return nil
		}

		run.detach()

		return errChanged
	}

	user, err := openProfile(run.service)
	if err != nil {
		return err
	}

	run.user = user
	// Check the duplicated worker token against the same identity used for targets.
	if !run.matches(user.token) {
		user.token.Close()

		run.user = nil

		return errUnverified
	}

	user.tray = run.tray
	run.workers.Go(user.run)

	return nil
}

func (run *runner) poll(ctx context.Context, now time.Time) error {
	err := run.reconcile(now)
	if err != nil || run.user == nil {
		return err
	}

	if run.paused {
		run.user.status.Store(tray.ServicePaused)

		return nil
	}

	config := run.user.config.Load()
	if config != run.config {
		run.config = config
		run.monitor.reset()
	}

	if config == nil {
		run.user.status.Store(tray.Paused)

		return nil
	}

	sample := run.sample()
	proc := run.monitor.tick(now, sample, run.native, config)

	broken := run.monitor.lastSample.IsZero()
	run.user.status.Store(tray.MonitorStatus(run.dryRun || config.DryRun, broken, sample.pressured(config)))

	if proc == nil {
		if broken && !run.broken {
			run.user.log.send(event{message: "invalid or incomplete sample; pressure reset"})
		}

		run.broken = broken

		return nil
	}

	entry := event{pid: proc.pid, private: proc.private, sample: sample, growth: proc.growth(now)}

	err = run.act(ctx, proc, &entry)
	if err != nil {
		entry.notice = tray.Failed
		entry.err = err
	}

	entry.reserve = entry.sample.reserve(config)
	run.user.log.send(entry)
	run.monitor.finish(time.Now(), proc, config, err)

	if errors.Is(err, errChanged) {
		run.detach()
	}

	return nil
}

func (run *runner) act(ctx context.Context, proc *process, entry *event) error {
	dry := run.dryRun || run.config.DryRun

	access := uint32(windows.PROCESS_QUERY_LIMITED_INFORMATION)

	if !dry {
		access |= windows.PROCESS_TERMINATE | windows.SYNCHRONIZE
	}

	handle, err := windows.OpenProcess(access, false, proc.pid)
	if err != nil {
		return err
	}

	defer windows.CloseHandle(handle)

	name, err := run.verify(handle, proc, run.config)
	if err != nil {
		return err
	}

	if !run.stillActive() || run.changes.Load() != run.generation {
		return errChanged
	}

	copy(entry.name[:], name)

	if run.config != run.user.config.Load() {
		return errUnverified
	}

	entry.sample = run.sample()
	if !entry.sample.pressured(run.config) || ctx.Err() != nil {
		return errUnverified
	}

	if dry {
		entry.notice = tray.DryRun

		return nil
	}

	err = terminate(handle, entry)
	if err != nil {
		return err
	}

	entry.notice = tray.Requested

	status, waitErr := windows.WaitForSingleObject(handle, 50)
	if waitErr != nil {
		entry.err = waitErr
	} else if status == windows.WAIT_OBJECT_0 {
		entry.notice = tray.Confirmed
	}

	return nil
}

func watch(ctx context.Context, changes *atomic.Uint64, controls serviceControls, dry bool) error {
	service := controls.pause != nil

	name, err := windows.UTF16PtrFromString(`Global\GoomSingleInstanceMutex`)
	if err != nil {
		return err
	}

	mutex, err := windows.CreateMutex(nil, false, name)
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}

	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_ACCESS_DENIED) && mutexExists(name) {
		return errors.New("already running")
	}

	if err != nil {
		return err
	}

	system, err := newNative(service)
	if err != nil {
		return err
	}

	run := &runner{native: system, monitor: newMonitor(), changes: changes, tray: controls.tray, dryRun: dry}
	defer run.workers.Wait()
	defer run.detach()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case paused := <-controls.pause:
			run.paused = paused
			run.monitor.reset()
			run.broken = false
		case <-ticker.C:
			err = run.poll(ctx, time.Now())
			if err != nil && !service {
				return err
			}
		}
	}
}

// CreateMutex requests full access, which a service-owned mutex can deny.
// OpenMutex only looks up the name, so access denied here also indicates a match.
func mutexExists(name *uint16) bool {
	mutex, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}

	windows.CloseHandle(mutex)

	return true
}
