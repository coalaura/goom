package main

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"goom/internal/desktop"
	"goom/internal/tray"

	"golang.org/x/sys/windows"
)

const logName = desktop.LogName

type event struct {
	when    time.Time
	message string
	notice  tray.Notice
	pid     uint32
	private uint64
	sample  memory
	reserve uint64
	growth  float64
	name    [maxName + 1]uint16
	err     error
	code    syscall.Errno
}

type logger struct {
	events  chan event
	alerts  chan tray.Update
	dropped atomic.Uint64
	limit   atomic.Int64
	console bool
}

func (log *logger) send(entry event) {
	entry.when = time.Now()

	if entry.notice != 0 {
		entry.message = entry.notice.Message()

		select {
		case log.alerts <- tray.Update{Notice: entry.notice, PID: entry.pid, MiB: entry.private / mib, Name: entry.name}:
		default:
		}
	}

	select {
	case log.events <- entry:
	default:
		log.dropped.Add(1)
	}
}

// Coalesce bursts into one popup per status update, preferring actions.
func (log *logger) nextAlert() tray.Update {
	var update tray.Update

	for range len(log.alerts) {
		alert := <-log.alerts
		if update.Notice <= tray.Growth || alert.Notice != tray.Growth {
			update = alert
		}
	}

	return update
}

func (log *logger) run(root *os.Root) {
	var failures uint64

	for entry := range log.events {
		dropped := log.dropped.Swap(0)

		var line strings.Builder

		sample := entry.sample
		if sample.valid() {
			line.Grow(384)
		} else {
			line.Grow(160)
		}

		fmt.Fprintf(&line, "%s %s", entry.when.Format(time.RFC3339Nano), entry.message)

		if entry.pid != 0 {
			fmt.Fprintf(&line, " pid=%d private=%dMiB", entry.pid, entry.private/mib)
		}

		if entry.name[0] != 0 {
			fmt.Fprintf(&line, " image=%q", windows.UTF16ToString(entry.name[:]))
		}

		if entry.err != nil {
			fmt.Fprintf(&line, ": %v", entry.err)
		}

		if entry.code != 0 {
			fmt.Fprintf(&line, " (Windows error %d: %v)", entry.code, entry.code)
		}

		if dropped != 0 || failures != 0 {
			fmt.Fprintf(&line, " (dropped=%d write_errors=%d)", dropped, failures)
		}

		if sample.valid() {
			fmt.Fprintf(&line, " commit_used=%dMiB commit_limit=%dMiB", sample.used/mib, sample.limit/mib)
			fmt.Fprintf(&line, " commit_remaining=%dMiB commit_reserve=%dMiB", (sample.limit-sample.used)/mib, entry.reserve/mib)
			fmt.Fprintf(&line, " physical_available=%dMiB physical_total=%dMiB", sample.available/mib, sample.physical/mib)
			fmt.Fprintf(&line, " private_growth=%.1fMiB/s", entry.growth/mib)
		}

		line.WriteByte('\n')

		if log.console {
			fmt.Print(line.String())
		}

		err := log.write(root, line.String())
		if err != nil {
			failures++
			log.dropped.Add(dropped)
			fmt.Fprintln(os.Stderr, "goom.log:", err)
		} else {
			failures = 0
		}
	}
}

func (log *logger) write(root *os.Root, line string) error {
	info, err := root.Stat(logName)
	if err == nil && info.Size()+int64(len(line)) > log.limit.Load() {
		err = root.Rename(logName, logName+".1")
		if err != nil {
			return err
		}
	}

	file, err := root.OpenFile(logName, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}

	_, err = file.WriteString(line)
	closeErr := file.Close()

	if err != nil {
		return err
	}

	return closeErr
}
