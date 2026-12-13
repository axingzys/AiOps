package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

func (a *agentApp) handleProcessSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	a.processPreviewOnce.Do(func() { a.processPreviewGate = make(chan struct{}, 1) })
	select {
	case a.processPreviewGate <- struct{}{}:
		defer func() { <-a.processPreviewGate }()
	case <-ctx.Done():
		http.Error(w, "process collection busy", http.StatusServiceUnavailable)
		return
	}
	result, err := collectFullProcessSnapshot(ctx)
	if err != nil {
		http.Error(w, "process collection failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func collectFullProcessSnapshot(ctx context.Context) (agentprocess.Snapshot, error) {
	return agentprocess.CollectFullSnapshot(ctx, sanitizeProcessCommand, buildProcessDisplayName)
}
