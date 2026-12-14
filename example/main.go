package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	targetGiB  = 128
	chunkSize  = 64 << 20
	chunkCount = (targetGiB << 30) / chunkSize
)

func main() {
	fmt.Printf("PID %d, target %d GiB\n", os.Getpid(), targetGiB)

	pageSize := os.Getpagesize()
	workers := min(runtime.GOMAXPROCS(0)*2, chunkCount)
	chunks := make([][]byte, chunkCount)

	var (
		group     sync.WaitGroup
		allocated atomic.Uint64
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := time.Now()

	// attempt to log final score (if we can)
	go func() {
		sCtx, sCancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer sCancel()

		<-sCtx.Done()

		currentGiB := float64(allocated.Load()) / (1 << 30)

		fmt.Printf("exited after allocating %.2f/%d GiB in %s\n", currentGiB, targetGiB, time.Since(started))
	}()

	for worker := range workers {
		group.Go(func() {
			for index := worker; index < chunkCount; index += workers {
				chunk := make([]byte, chunkSize)

				// Write to every page so Windows has to back it with memory.
				for offset := 0; offset < len(chunk); offset += pageSize {
					chunk[offset] = 1
				}

				chunks[index] = chunk

				allocated.Add(chunkSize)
			}
		})
	}

	done := make(chan struct{})

	go func() {
		group.Wait()
		close(done)
	}()

	logProgress(started, &allocated, done)

	time.Sleep(30 * time.Second)

	runtime.KeepAlive(chunks)
}

func logProgress(started time.Time, allocated *atomic.Uint64, done <-chan struct{}) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	previous := started
	previousGiB := 0.0

	for {
		select {
		case <-ticker.C:
			now := time.Now()
			currentGiB := float64(allocated.Load()) / (1 << 30)
			speed := (currentGiB - previousGiB) / now.Sub(previous).Seconds()

			fmt.Printf("Allocated %.2f/%d GiB at %.2f GiB/s\n", currentGiB, targetGiB, speed)

			previous = now
			previousGiB = currentGiB
		case <-done:
			elapsed := time.Since(started).Seconds()

			fmt.Printf("Allocated %d GiB in %.2fs (%.2f GiB/s average)\n", targetGiB, elapsed, targetGiB/elapsed)

			return
		}
	}
}
