package tray

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	statusOffline uint32 = iota
	Paused
	statusWatching
	statusPressure
	statusInvalid
	ServicePaused
	statusDry uint32 = 1 << 8
	Service   uint32 = 1 << 9
)

const (
	Growth Notice = iota + 1
	Failed
	DryRun
	Requested
	Confirmed
)

const (
	MaxName         = 255
	PipePrefix      = `\\.\pipe\goom-tray-`
	Access          = windows.FILE_GENERIC_READ | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_DATA
	Pause      byte = 1
	Resume     byte = 2
)

type Notice uint32

// Fixed-width, pointer-free message shared by the monitor and its child.
type Update struct {
	MiB    uint64
	PID    uint32
	Notice Notice
	Status uint32
	Name   [MaxName + 1]uint16
	_      uint32
}

var noticeMessages = [...]string{
	Growth:    "rapid private commit growth",
	Failed:    "action skipped or failed",
	DryRun:    "dry run: would terminate",
	Requested: "termination requested; exit unconfirmed",
	Confirmed: "termination requested; exit confirmed",
}

func (notice Notice) Message() string {
	return noticeMessages[notice]
}

func (update *Update) Bytes() []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(update)), unsafe.Sizeof(*update))
}

func (update *Update) popup() (string, string) {
	var (
		title   string
		message string
	)

	switch update.Notice {
	case Growth:
		title = "goom: High memory use"
		message = "Memory use is rising quickly for %s."
	case Failed:
		title = "goom: Low memory"
		message = "goom didn't close %s. Check the log for details."
	case DryRun:
		title = "goom: Dry run - no apps closed"
		message = "goom would have closed %s to free up memory."
	case Requested:
		title = "goom: Windows is low on memory"
		message = "goom asked Windows to close %s. It may still be running."
	case Confirmed:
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

func MonitorStatus(dry, broken, pressured bool) uint32 {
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

	switch status &^ (statusDry | Service) {
	case ServicePaused:
		return "Service paused"
	case Paused:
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
