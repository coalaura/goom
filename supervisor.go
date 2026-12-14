package main

import "time"

func superviseTray(stop <-chan struct{}, serve func() error, report func(error)) {
	var delay time.Duration

	for {
		select {
		case <-stop:
			return
		default:
		}

		started := time.Now()

		err := serve()
		if err == nil {
			return
		}

		report(err)

		if time.Since(started) >= time.Minute {
			delay = 0
		}

		delay = min(30*time.Second, max(time.Second, delay*2))

		select {
		case <-stop:
			return
		case <-time.After(delay):
		}
	}
}
