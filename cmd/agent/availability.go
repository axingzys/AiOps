package main

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

var availabilitySlots = make(chan struct{}, 4)

func (a *agentApp) handleAvailabilityProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	select {
	case availabilitySlots <- struct{}{}:
		defer func() { <-availabilitySlots }()
	default:
		http.Error(w, "probe capacity reached", http.StatusTooManyRequests)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	var config availabilityprobe.Config
	if json.NewDecoder(r.Body).Decode(&config) != nil || availabilityprobe.Validate(&config) != nil {
		http.Error(w, "invalid probe configuration", http.StatusBadRequest)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "application/json")
	// Per-request deadlines and concurrency limits are independent of collection.
	config.LocalExecution = true
	result := availabilityprobe.Run(r.Context(), config)
	_ = json.NewEncoder(w).Encode(result)
}
