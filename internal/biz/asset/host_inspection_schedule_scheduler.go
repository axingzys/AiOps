package asset

import (
	"context"
	"sync"
	"time"

	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

type HostInspectionScheduleScheduler struct {
	useCase              *HostInspectionScheduleUseCase
	scanInterval         time.Duration
	notificationInterval time.Duration
	mu                   sync.Mutex
	cancel               context.CancelFunc
	done                 chan struct{}
	started              bool
}

func NewHostInspectionScheduleScheduler(useCase *HostInspectionScheduleUseCase, scanInterval, notificationInterval time.Duration) *HostInspectionScheduleScheduler {
	if scanInterval <= 0 {
		scanInterval = 30 * time.Second
	}
	if notificationInterval <= 0 {
		notificationInterval = 30 * time.Second
	}
	return &HostInspectionScheduleScheduler{
		useCase:              useCase,
		scanInterval:         scanInterval,
		notificationInterval: notificationInterval,
	}
}

func (s *HostInspectionScheduleScheduler) Start(ctx context.Context) {
	if s == nil || s.useCase == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}

	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	s.started = true
	go s.loop(workerCtx, done)
}

func (s *HostInspectionScheduleScheduler) Stop(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	if !s.started || s.cancel == nil || s.done == nil {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancel
	done := s.done
	s.mu.Unlock()

	cancel()
	select {
	case <-done:
		s.mu.Lock()
		if s.done == done {
			s.cancel = nil
			s.done = nil
			s.started = false
		}
		s.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *HostInspectionScheduleScheduler) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	var workers sync.WaitGroup
	// Slow exports or remote delivery must not delay the next scheduled run.
	run := func(interval time.Duration, work func(context.Context)) {
		defer workers.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		work(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				work(ctx)
			}
		}
	}
	workers.Add(2)
	go run(s.scanInterval, s.runDue)
	go run(s.notificationInterval, s.dispatchNotifications)
	workers.Wait()
}

func (s *HostInspectionScheduleScheduler) runDue(ctx context.Context) {
	if s == nil || s.useCase == nil {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := s.useCase.RunDueOnce(ctx)
		if err != nil {
			appLogger.Warn("主机定时巡检调度执行失败", zap.Error(err))
			return
		}
		if !worked {
			return
		}
	}
}

func (s *HostInspectionScheduleScheduler) dispatchNotifications(ctx context.Context) {
	if s == nil || s.useCase == nil {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := s.useCase.DispatchCompletedNotificationsOnce(ctx)
		if err != nil {
			appLogger.Warn("主机定时巡检通知发送失败", zap.Error(err))
			return
		}
		if !worked {
			return
		}
	}
}
