package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

func (a *agentApp) handleProcessPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request agentprocess.Request
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid process preview request", http.StatusBadRequest)
		return
	}
	if _, _, err := request.Compile(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	a.processPreviewOnce.Do(func() { a.processPreviewGate = make(chan struct{}, 1) })
	select {
	case a.processPreviewGate <- struct{}{}:
		defer func() { <-a.processPreviewGate }()
	case <-ctx.Done():
		http.Error(w, "process collection busy", http.StatusServiceUnavailable)
		return
	}
	result, err := collectProcessPreview(ctx, request)
	if err != nil {
		http.Error(w, "process collection incomplete", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func collectProcessPreview(ctx context.Context, request agentprocess.Request) (agentprocess.Result, error) {
	namePattern, commandPattern, err := request.Compile()
	if err != nil {
		return agentprocess.Result{}, err
	}
	processes, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return agentprocess.Result{}, err
	}
	result := agentprocess.Result{}
	if request.IncludeCPU {
		result.CPUPercent = new(float64)
	}
	if request.IncludeMemory {
		result.MemoryPercent = new(float64)
	}
	for _, proc := range processes {
		if err := ctx.Err(); err != nil {
			return agentprocess.Result{}, err
		}
		if proc.Pid <= 0 {
			continue
		}
		if namePattern != nil {
			name, err := proc.NameWithContext(ctx)
			if err != nil {
				if processPreviewExited(err) {
					continue
				}
				return agentprocess.Result{}, fmt.Errorf("read process name: %w", err)
			}
			if !namePattern.MatchString(name) {
				continue
			}
		}
		if commandPattern != nil {
			command, err := proc.CmdlineWithContext(ctx)
			if err != nil {
				if processPreviewExited(err) {
					continue
				}
				return agentprocess.Result{}, fmt.Errorf("read process command: %w", err)
			}
			if !commandPattern.MatchString(command) {
				continue
			}
		}
		if request.IncludeCPU {
			value, err := proc.CPUPercentWithContext(ctx)
			if err != nil {
				if processPreviewExited(err) {
					continue
				}
				return agentprocess.Result{}, err
			}
			*result.CPUPercent = max(*result.CPUPercent, value)
		}
		if request.IncludeMemory {
			value, err := proc.MemoryPercentWithContext(ctx)
			if err != nil {
				if processPreviewExited(err) {
					continue
				}
				return agentprocess.Result{}, err
			}
			*result.MemoryPercent = max(*result.MemoryPercent, float64(value))
		}
		result.Count++
	}
	if err := ctx.Err(); err != nil {
		return agentprocess.Result{}, err
	}
	result.Complete, result.CollectedAt = true, time.Now()
	return result, nil
}

func processPreviewExited(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, process.ErrorProcessNotRunning) || errors.Is(err, syscall.ESRCH)
}
