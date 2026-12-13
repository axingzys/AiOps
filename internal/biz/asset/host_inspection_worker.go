package asset

import (
	"context"
	"sync"
	"time"

	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

type HostInspectionWorker struct {
	useCase  *HostInspectionUseCase
	interval time.Duration
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
}

func NewHostInspectionWorker(useCase *HostInspectionUseCase, interval time.Duration) *HostInspectionWorker {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &HostInspectionWorker{
		useCase:  useCase,
		interval: interval,
	}
}

func (w *HostInspectionWorker) Start(ctx context.Context) {
	if w == nil || w.useCase == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		return
	}
	workerCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	done := make(chan struct{})
	w.done = done
	// This limit is per service instance. ClaimReport also enforces each batch's
	// limit in the database, including when several instances share the queue.
	var workers sync.WaitGroup
	for i := 0; i < w.useCase.cfg.GetMaxBatchConcurrency(); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ticker := time.NewTicker(w.interval)
			defer ticker.Stop()
			w.drain(workerCtx)
			for {
				select {
				case <-workerCtx.Done():
					return
				case <-ticker.C:
					w.drain(workerCtx)
				}
			}
		}()
	}
	go func() {
		workers.Wait()
		close(done)
	}()
}

func (w *HostInspectionWorker) Stop(ctx context.Context) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	cancel, done := w.cancel, w.done
	w.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		w.mu.Lock()
		if w.done == done {
			w.cancel = nil
			w.done = nil
		}
		w.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *HostInspectionWorker) drain(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := w.useCase.RunWorkerOnce(ctx)
		if err != nil {
			appLogger.Warn("主机巡检 worker 执行失败", zap.Error(err))
			return
		}
		if !worked {
			return
		}
	}
}
