package gui

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	historyLimit    = 200
	readLimit       = 128 << 10
	detailSeparator = "   \u00b7   "
)

type activity struct {
	previous os.FileInfo
	offset   int64
	buffer   []byte
}

type activityRow struct {
	title, detail, stamp string
	warning, success     bool
}

// Read complete records only. Revisit an unfinished last line on the next
// change and bound both the initial read and catch-up after minimizing.
func (log *activity) read(file *os.File) ([]activityRow, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	offset := log.offset

	if log.previous == nil || !os.SameFile(log.previous, info) || info.Size() < log.previous.Size() {
		offset = 0
	} else if info.Size() == log.previous.Size() {
		if info.ModTime().Equal(log.previous.ModTime()) {
			return nil, nil
		}

		offset = 0
	}

	start := max(offset, info.Size()-readLimit)

	if log.buffer == nil {
		log.buffer = make([]byte, readLimit)
	}

	data := log.buffer[:info.Size()-start]

	_, err = file.ReadAt(data, start)
	if err != nil {
		return nil, err
	}

	log.previous = info
	log.offset = offset

	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return nil, nil
	}

	log.offset = start + int64(end+1)
	data = data[:end]
	lines := make([]activityRow, 0, min(historyLimit, bytes.Count(data, []byte{'\n'})+1))

	for len(data) > 0 && len(lines) < historyLimit {
		index := bytes.LastIndexByte(data, '\n')
		if index < 0 && start != offset {
			break
		}

		line := bytes.TrimSpace(data[index+1:])
		if len(line) > 0 {
			lines = append(lines, formatLine(string(line[:min(len(line), 1024)])))
		}

		data = data[:max(index, 0)]
	}

	return lines, nil
}

func (row *activityRow) process(message, process string) {
	pid, usage, _ := strings.Cut(process, " private=")
	memory, suffix, found := strings.Cut(usage, "MiB")

	if !found || pid == "" {
		return
	}

	mib, err := strconv.ParseUint(memory, 10, 64)
	if err != nil {
		return
	}

	var name string

	image, named := strings.CutPrefix(suffix, " image=")
	if named {
		quoted, err := strconv.QuotedPrefix(image)
		if err != nil {
			return
		}

		name, _ = strconv.Unquote(quoted)
		suffix = image[len(quoted):]
	}

	switch message {
	case "termination requested; exit confirmed":
		row.title = "Terminated"
		row.warning = true
	case "termination requested; exit unconfirmed":
		row.title = "Termination requested"
		row.warning = true
	case "rapid private commit growth":
		row.title = "Rapid memory growth"
		row.warning = true
	case "action skipped or failed":
		row.title = "Action skipped or failed"
		row.warning = true
	case "dry run: would terminate":
		row.title = "Dry run: would terminate"
	default:
		row.title = message
	}

	size := memory + " MiB"

	if mib >= 1024 {
		size = strconv.FormatFloat(float64(mib)/1024, 'f', 1, 64) + " GiB"
	}

	// Keep the full memory snapshot in the log only.
	suffix, _, _ = strings.Cut(suffix, " commit_used=")
	row.detail = "PID " + pid + detailSeparator + size + suffix

	if name != "" {
		row.detail = name + detailSeparator + row.detail
	}
}

func formatLine(line string) activityRow {
	stamp, event, _ := strings.Cut(line, " ")

	when, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return activityRow{title: line}
	}

	row := activityRow{stamp: when.Local().Format("Jan 02    15:04:05"), title: event}

	message, process, found := strings.Cut(event, " pid=")
	if found {
		row.process(message, process)

		return row
	}

	message, suffix, _ := strings.Cut(event, " (")
	message, reason, _ := strings.Cut(message, ": ")

	switch message {
	case "monitor started":
		row.title = "Memory monitoring started"
		row.success = true
	case "monitor stopped":
		row.title = "Memory monitoring stopped"
	case "configuration loaded":
		row.title = "Configuration loaded"
		row.success = true
	case "monitor paused":
		row.title = "Memory monitoring paused"
		row.warning = true
	case "tray unavailable; retrying":
		row.title = "Reconnecting to the system tray"
		row.warning = true
	case "invalid or incomplete sample; pressure reset":
		row.title = "Incomplete memory sample"
		row.warning = true
	default:
		return row
	}

	row.detail = reason

	if suffix != "" {
		row.detail = strings.TrimSpace(reason + " (" + suffix)
	}

	return row
}
