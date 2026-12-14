package main

import (
	"fmt"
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
	var title string

	switch update.Notice {
	case noticeGrowth:
		title = "Rapid memory growth"
	case noticeFailed:
		title = "Action skipped or failed"
	case noticeDryRun:
		title = "Dry run: would terminate"
	case noticeRequested:
		title = "Termination requested; exit unconfirmed"
	case noticeConfirmed:
		title = "Process exited after termination request"
	default:
		return "", ""
	}

	body := fmt.Sprintf("PID %d, %d MiB private commit", update.PID, update.MiB)

	if update.Name[0] != 0 {
		body += "\n" + windows.UTF16ToString(update.Name[:])
	}

	return "goom: " + title, body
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
