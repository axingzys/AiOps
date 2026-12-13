package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/time/rate"
)

const applicationLogHostQueue = 256 << 20
const applicationLogQueueReservation = 8 << 20

// All sources share one budget. Quiet sources also pass through the FIFO
// semaphore; slow uploads cannot create unbounded parallel requests.
type applicationLogHostBudget struct {
	slots      chan struct{}
	reads      *rate.Limiter
	mu         sync.Mutex
	queues     map[string]int64
	reserved   int64
	scanFailed bool
}

func newApplicationLogHostBudget(root string) *applicationLogHostBudget {
	b := &applicationLogHostBudget{slots: make(chan struct{}, 8), reads: rate.NewLimiter(2<<20, 2<<20), queues: map[string]int64{}}
	// Include retained queues from disabled/deleted sources in the disk limit.
	files, err := filepath.Glob(filepath.Join(root, "*", "batch-*.json"))
	if err != nil {
		b.scanFailed = true
	}
	for _, name := range files {
		st, err := os.Stat(name)
		if err != nil {
			b.scanFailed = true
			continue
		}
		b.queues[filepath.Dir(name)] += st.Size()
	}
	return b
}
func (b *applicationLogHostBudget) enter(ctx context.Context) bool {
	if b == nil {
		return true
	}
	select {
	case b.slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}
func (b *applicationLogHostBudget) leave() {
	if b != nil {
		<-b.slots
	}
}
func (b *applicationLogHostBudget) beginRead() bool {
	if b == nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.scanFailed {
		return false
	}
	used := b.reserved
	for _, size := range b.queues {
		used += size
	}
	if used+applicationLogQueueReservation > applicationLogHostQueue {
		return false
	}
	b.reserved += applicationLogQueueReservation
	return true
}
func (b *applicationLogHostBudget) endRead() {
	if b != nil {
		b.mu.Lock()
		b.reserved -= applicationLogQueueReservation
		b.mu.Unlock()
	}
}
func (b *applicationLogHostBudget) queue(dir string, bytes int64) {
	if b != nil {
		b.mu.Lock()
		b.queues[dir] = bytes
		b.mu.Unlock()
	}
}
