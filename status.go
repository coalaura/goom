package main

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	statusOffline uint32 = iota
	statusPaused
	statusWatching
	statusPressure
	statusInvalid
	statusServicePaused
	statusDry     uint32 = 1 << 8
	statusService uint32 = 1 << 9
)

const (
	noticeGrowth notice = iota + 1
	noticeFailed
	noticeDryRun
	noticeRequested
	noticeConfirmed
)

type notice uint32

// Fixed-width, pointer-free message shared by the monitor and its child.
type trayUpdate struct {
	MiB    uint64
	PID    uint32
	Notice notice
	Status uint32
	Name   [maxName + 1]uint16
	_      uint32
}

var noticeMessages = [...]string{
	noticeGrowth:    "rapid private commit growth",
	noticeFailed:    "action skipped or failed",
	noticeDryRun:    "dry run: would terminate",
	noticeRequested: "termination requested; exit unconfirmed",
	noticeConfirmed: "termination requested; exit confirmed",
}

func (update *trayUpdate) bytes() []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(update)), unsafe.Sizeof(*update))
}

func (update *trayUpdate) popup() (string, string) {
	var (
		title   string
		message string
	)

	switch update.Notice {
	case noticeGrowth:
		title = "goom: High memory use"
		message = "Memory use is rising quickly for %s."
	case noticeFailed:
		title = "goom: Low memory"
		message = "goom didn't close %s. Check the log for details."
	case noticeDryRun:
		title = "goom: Dry run - no apps closed"
		message = "goom would have closed %s to free up memory."
	case noticeRequested:
		title = "goom: Windows is low on memory"
		message = "goom asked Windows to close %s. It may still be running."
	case noticeConfirmed:
		title = "goom: Windows was low on memory"
		message = "goom closed %s to free up memory."
	default:
		return "", ""
	}

	name := windows.UTF16ToString(update.Name[:])
	if name == "" {
		name = "an app"
	} else if update.Name[120] != 0 {
		// A rune can take two of the balloon's 255 UTF-16 code units.
		name = fmt.Sprintf("%.60s...", name)
	}

	var body strings.Builder

	body.Grow(len(message) + len(name) + 56)

	fmt.Fprintf(&body, message, name)

	if update.MiB >= 1024 {
		fmt.Fprintf(&body, "\nMemory use: %.1f GiB", float64(update.MiB)/1024)
	} else {
		fmt.Fprintf(&body, "\nMemory use: %d MiB", update.MiB)
	}

	fmt.Fprintf(&body, "  |  PID %d", update.PID)

	return title, body.String()
}

func monitorStatus(dry, broken, pressured bool) uint32 {
	status := statusWatching

	if broken {
		status = statusInvalid
	} else if pressured {
		status = statusPressure
	}

	if dry {
		status |= statusDry
	}

	return status
}

func statusText(status uint32) string {
	var text string

	switch status &^ (statusDry | statusService) {
	case statusServicePaused:
		return "Service paused"
	case statusPaused:
		return "Paused - check goom.yml"
	case statusWatching:
		text = "Monitoring"
	case statusPressure:
		text = "Low commit headroom"
	case statusInvalid:
		text = "Incomplete memory sample"
	default:
		return "Waiting for monitor"
	}

	if status&statusDry != 0 {
		text += " (dry run)"
	}

	return text
}
