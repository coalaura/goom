package gui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLiveActivity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "goom.log")

	var log activity

	appendAndRead := func(data string, want ...string) {
		t.Helper()

		file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}

		defer file.Close()

		_, err = file.WriteString(data)
		if err != nil {
			t.Fatal(err)
		}

		lines, err := log.read(file)
		titles := make([]string, len(lines))

		for index := range lines {
			titles[index] = lines[index].title
		}

		if err != nil || !slices.Equal(titles, want) {
			t.Fatalf("got %q, %v; want %q", titles, err, want)
		}
	}

	appendAndRead(strings.Repeat("x", readLimit)+"\nfirst\r\nsecond\nthi", "second", "first")
	appendAndRead("rd\n", "third")
	appendAndRead("fourth\n", "fourth")

	err := os.Rename(path, path+".1")
	if err != nil {
		t.Fatal(err)
	}

	appendAndRead("replacement\n", "replacement")

	err = os.Truncate(path, 0)
	if err != nil {
		t.Fatal(err)
	}

	appendAndRead("fresh\n", "fresh")

	err = os.Rename(path, path+".2")
	if err != nil {
		t.Fatal(err)
	}

	appendAndRead("rotated again\n", "rotated again")
}

func TestActivityDetails(t *testing.T) {
	line := `2026-04-04T11:10:01.123Z termination requested; exit confirmed pid=789 private=456MiB image="Browser App.exe" (dropped=1 write_errors=0)`
	formatted := formatLine(line)

	if formatted.title != "Terminated" || formatted.detail != "Browser App.exe   \u00b7   PID 789   \u00b7   456 MiB (dropped=1 write_errors=0)" || formatted.stamp == "" {
		t.Fatal(formatted)
	}

	withSnapshot := formatLine(line + " commit_used=31744MiB commit_limit=32768MiB commit_remaining=1024MiB commit_reserve=2048MiB physical_available=8192MiB physical_total=16384MiB private_growth=0.0MiB/s")
	if withSnapshot != formatted {
		t.Fatal(withSnapshot)
	}

	growth := formatLine("2026-04-04T11:10:01Z rapid private commit growth pid=789 private=1536MiB")
	if growth.title != "Rapid memory growth" || growth.detail != "PID 789   \u00b7   1.5 GiB" || !growth.warning {
		t.Fatal(growth)
	}

	failure := formatLine("2026-04-04T11:10:01Z action skipped or failed pid=42 private=99MiB: access denied")
	if failure.detail != "PID 42   \u00b7   99 MiB: access denied" {
		t.Fatal(failure)
	}
}
