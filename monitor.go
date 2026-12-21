package main

import (
	"cmp"
	"slices"
	"time"
)

const (
	interval = 200 * time.Millisecond
	maxProcs = 4096
	mib      = 1 << 20
)

type memory struct {
	used      uint64
	limit     uint64
	physical  uint64
	available uint64
}

type process struct {
	pid          uint32
	created      uint64
	private      uint64
	baseline     uint64
	growingSince time.Time
	increases    uint32
	retryAfter   time.Time
	eligible     bool
	rogue        bool
}

type Monitor struct {
	current      []process
	next         []process
	lastScan     time.Time
	lastSample   time.Time
	recoverUntil time.Time
	pressure     int
}

type scanner interface {
	snapshot([]process, uint64) ([]process, bool)
	eligible(*process, *Config) bool
	warn(*process, *Config)
}

func (sample memory) valid() bool {
	return sample.limit != 0 && sample.used <= sample.limit && sample.physical != 0
}

func (sample memory) reserve(config *Config) uint64 {
	// An absolute reserve must not consume most of a small commit limit.
	reserve := min(config.HeadroomMiB*mib, sample.limit/10)

	return max(reserve, sample.limit/100*config.HeadroomPercent)
}

func (sample memory) pressured(config *Config) bool {
	return sample.valid() && sample.limit-sample.used < sample.reserve(config)
}

func (proc *process) observe(previous *process, last, now time.Time, sample memory, config *Config) {
	proc.baseline = proc.private
	proc.growingSince = now
	proc.rogue = false

	if previous == nil || previous.created != proc.created {
		return
	}

	proc.retryAfter = previous.retryAfter

	if proc.private <= previous.private {
		return
	}

	proc.baseline = previous.baseline
	proc.growingSince = previous.growingSince
	proc.increases = previous.increases + 1

	// Keep a recent growth rate without retaining a history per PID.
	if now.Sub(proc.growingSince) > 2*time.Second {
		proc.baseline = previous.private - (previous.private-previous.baseline)/2
		proc.growingSince = last.Add(-last.Sub(previous.growingSince) / 2)
	}

	proc.rogue = config.RoguePercent > 0 && proc.private > sample.physical/100*config.RoguePercent && proc.growth(now) >= 16*mib
}

func (proc *process) growth(now time.Time) float64 {
	elapsed := now.Sub(proc.growingSince)
	if elapsed < time.Second || proc.increases < 2 {
		return 0
	}

	return float64(proc.private-proc.baseline) / elapsed.Seconds()
}

func (monitor *Monitor) reset() {
	clear(monitor.current)
	clear(monitor.next)

	monitor.current = monitor.current[:0]
	monitor.next = monitor.next[:0]
	monitor.lastSample = time.Time{}
	monitor.lastScan = time.Time{}
	monitor.pressure = 0
}

func (monitor *Monitor) track(source scanner, sample memory, config *Config, now time.Time) bool {
	entries, ok := source.snapshot(monitor.next[:0], config.MinimumProcessMiB*mib)
	if !ok {
		return false
	}

	slices.SortFunc(entries, comparePID)

	previous := monitor.current

	// Merge the sorted snapshots. A PID match is only a hint until creation time matches.
	for index := range entries {
		proc := &entries[index]

		for len(previous) > 0 && previous[0].pid < proc.pid {
			previous = previous[1:]
		}

		var prior *process

		if len(previous) > 0 && previous[0].pid == proc.pid && previous[0].created == proc.created {
			prior = &previous[0]
		}

		if prior != nil && prior.eligible {
			proc.eligible = true
		} else {
			proc.eligible = source.eligible(proc, config)
		}

		if prior != nil && !prior.eligible {
			prior = nil
		}

		proc.observe(prior, monitor.lastScan, now, sample, config)

		if proc.eligible && proc.rogue && (prior == nil || !prior.rogue) {
			source.warn(proc, config)
		}
	}

	monitor.next = monitor.current[:0]
	monitor.current = entries
	monitor.lastScan = now

	return true
}

func (monitor *Monitor) tick(now time.Time, sample memory, source scanner, config *Config) *process {
	if !sample.valid() {
		monitor.reset()

		return nil
	}

	if now.Sub(monitor.lastSample) > 2*interval {
		monitor.reset()
	}

	monitor.lastSample = now

	pressured := sample.pressured(config)

	if pressured || now.Sub(monitor.lastScan) >= time.Second {
		ok := monitor.track(source, sample, config, now)
		if !ok {
			monitor.reset()

			return nil
		}
	}

	if !pressured || now.Before(monitor.recoverUntil) {
		monitor.pressure = 0

		return nil
	}

	monitor.pressure = min(monitor.pressure+1, config.PressureSamples)
	if monitor.pressure < config.PressureSamples {
		return nil
	}

	return monitor.victim(now, config)
}

func (monitor *Monitor) victim(now time.Time, config *Config) *process {
	var (
		best      *process
		bestScore float64
	)

	for index := range monitor.current {
		proc := &monitor.current[index]
		if !proc.eligible || proc.private < config.MinimumProcessMiB*mib || now.Before(proc.retryAfter) {
			continue
		}

		// Project two seconds of sustained growth, capped at the process's current size.
		size := float64(proc.private)
		score := size + min(size, 2*proc.growth(now))

		if proc.rogue {
			score *= 1.5
		}

		if score > bestScore {
			best = proc
			bestScore = score
		}
	}

	return best
}

func (monitor *Monitor) finish(now time.Time, proc *process, config *Config, err error) {
	monitor.pressure = 0

	if err != nil {
		proc.retryAfter = now.Add(30 * time.Second)

		return
	}

	monitor.recoverUntil = now.Add(time.Duration(config.RecoverySeconds) * time.Second)
}

func newMonitor() *Monitor {
	return &Monitor{
		current: make([]process, 0, maxProcs),
		next:    make([]process, 0, maxProcs),
	}
}

func comparePID(left, right process) int {
	return cmp.Compare(left.pid, right.pid)
}
