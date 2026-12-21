package main

import (
	"errors"
	"os"
	"testing"
	"time"
)

type testScanner struct {
	processes []process
	failed    bool
	denied    bool
	warnings  int
}

var (
	healthy  = memory{used: 12 << 30, limit: 32 << 30, physical: 16 << 30}
	pressure = memory{used: 31 << 30, limit: 32 << 30, physical: 16 << 30}
)

func (source *testScanner) snapshot(dst []process, minimum uint64) ([]process, bool) {
	return append(dst, source.processes...), !source.failed
}

func (source *testScanner) eligible(*process, *Config) bool {
	return !source.denied
}

func (source *testScanner) warn(*process, *Config) {
	source.warnings++
}

func TestConfig(t *testing.T) {
	invalid := []string{"exlude: [editor]", "exclude: [x]\nexclude: []", "exclude: ['']", "headroom_percent: 100", "pressure_samples: 1", "exclude: []\n---\nexclude: []", "null", "dry_run: maybe"}

	for _, text := range invalid {
		_, err := decodeConfig([]byte(text))
		if err == nil {
			t.Errorf("unexpectedly accepted %q", text)
		}
	}

	config, err := decodeConfig([]byte("exclude: [\"\u00c4pp\"]"))
	if err != nil || !config.excluded("my\u00e4pp.exe") || config.excluded("other.exe") || !config.excluded("") {
		t.Fatalf("bad exclusion: %+v, %v", config, err)
	}

	_, err = decodeConfig([]byte("exclude:\n  # legacy empty list\n"))
	if err != nil {
		t.Fatal(err)
	}
}

func TestPressure(t *testing.T) {
	config := defaults(t)
	small := memory{used: 3 << 30, limit: 4 << 30, physical: 4 << 30}

	if small.pressured(&config) {
		t.Fatal("oversized reserve on small machine")
	}

	monitor := newMonitor()
	source := newTestScanner()
	now := time.Now()

	for range 25 {
		source.processes[0].private += 32 * mib

		victim := monitor.tick(now, healthy, source, &config)
		if victim != nil {
			t.Fatal("growth alone selected a victim")
		}

		now = now.Add(interval)
	}

	if source.warnings != 1 {
		t.Fatalf("got %d warnings", source.warnings)
	}

	for index := range 12 {
		sample := pressure

		if index == 3 {
			sample = memory{}
		}

		source.failed = index == 7

		victim := monitor.tick(now, sample, source, &config)
		if (victim != nil) != (index == 11) {
			t.Fatalf("unexpected decision on sample %d", index)
		}

		now = now.Add(interval)
	}
}

func TestConfigReload(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	defer root.Close()

	var file configFile

	_, err = file.reload(root)
	if err != nil {
		t.Fatal(err)
	}

	err = root.Remove(configName)
	if err != nil {
		t.Fatal(err)
	}

	_, err = file.reload(root)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing file silently replaced with defaults")
	}

	invalid := [][]byte{[]byte("exlude: [editor]"), make([]byte, maxConfigBytes+1)}

	for _, data := range invalid {
		err = root.WriteFile(configName, data, 0600)
		if err != nil {
			t.Fatal(err)
		}

		for range 2 {
			_, err = file.reload(root)
			if err == nil {
				t.Fatal("invalid config enabled monitoring")
			}
		}
	}

	err = root.WriteFile(configName, []byte("dry_run: true\n"), 0600)
	if err != nil {
		t.Fatal(err)
	}

	changed, err := file.reload(root)
	if err != nil || !changed || !file.config.DryRun {
		t.Fatal("did not recover from invalid config")
	}
}

func TestIdentityAndBackoff(t *testing.T) {
	monitor := newMonitor()
	source := newTestScanner()
	config := defaults(t)
	now := time.Now()

	for index := range 40 {
		switch index {
		case 10:
			source.processes[0].created++
		case 32:
			monitor.reset()
			source.denied = true
		}

		victim := monitor.tick(now, pressure, source, &config)

		switch index {
		case 3:
			if victim == nil {
				t.Fatal("expected selection")
			}

			monitor.finish(now, victim, &config, errors.New("denied"))
		case 10, 28:
			if victim == nil || victim.growth(now) != 0 {
				t.Fatalf("unexpected victim on sample %d", index)
			}

			monitor.finish(now, victim, &config, nil)
		default:
			if victim != nil {
				t.Fatalf("unexpected selection on sample %d", index)
			}
		}

		now = now.Add(interval)
	}
}

func TestPollAllocations(t *testing.T) {
	monitor := newMonitor()
	source := newTestScanner()
	config := defaults(t)
	now := time.Now()

	for pid := range 64 {
		source.processes = append(source.processes, process{pid: uint32(200 - pid), created: 1, private: 512 * mib})
	}

	samples := []memory{healthy, pressure}

	for _, sample := range samples {
		allocs := testing.AllocsPerRun(1000, func() {
			source.processes[0].private += 8 * mib
			monitor.tick(now, sample, source, &config)
			now = now.Add(interval)
		})

		if allocs != 0 {
			t.Fatalf("%v allocations per poll", allocs)
		}
	}
}

func defaults(t *testing.T) Config {
	t.Helper()

	config, err := decodeConfig(defaultConfig)
	if err != nil {
		t.Fatal(err)
	}

	return config
}

func newTestScanner() *testScanner {
	return &testScanner{processes: []process{{pid: 100, created: 1, private: 10 << 30}}}
}
