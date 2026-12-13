// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// ExecutorRegistry is safe for concurrent startup registration and worker
// lookups. An action has exactly one executor; duplicate registrations fail.
type ExecutorRegistry struct {
	mu        sync.RWMutex
	executors map[string]OperationExecutor
}

// RegisteredActions returns a stable snapshot for composition validation. It
// exposes no executor implementation and does not permit mutation.
func (r *ExecutorRegistry) RegisteredActions() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	actions := make([]string, 0, len(r.executors))
	for action := range r.executors {
		actions = append(actions, action)
	}
	r.mu.RUnlock()
	sort.Strings(actions)
	return actions
}

func NewExecutorRegistry() *ExecutorRegistry {
	return &ExecutorRegistry{executors: make(map[string]OperationExecutor)}
}

func (r *ExecutorRegistry) Register(action string, executor OperationExecutor) error {
	if r == nil {
		return errorsRegistry("registry is nil")
	}
	action = strings.TrimSpace(action)
	if action == "" {
		return errorsRegistry("action is empty")
	}
	if executor == nil {
		return errorsRegistry("executor is nil")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.executors[action]; exists {
		return fmt.Errorf("register operation executor %q: already registered", action)
	}
	r.executors[action] = executor
	return nil
}

func (r *ExecutorRegistry) Resolve(action string) (OperationExecutor, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: registry is nil", ErrUnsupportedAction)
	}
	r.mu.RLock()
	executor, ok := r.executors[action]
	r.mu.RUnlock()
	if !ok || executor == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}
	return executor, nil
}

func (r *ExecutorRegistry) verifyIsolatedKindTargetBinding(target *IsolatedKindTargetGate) error {
	if r == nil || target == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for action, executor := range r.executors {
		bound, ok := executor.(IsolatedKindTargetBoundExecutor)
		if !ok || bound.VerifyIsolatedKindTargetBinding(target) != nil {
			return fmt.Errorf("%w: executor %q is not bound to the sealed target", ErrIsolatedKindTargetNotTrusted, action)
		}
	}
	return nil
}

func errorsRegistry(message string) error {
	return fmt.Errorf("operation executor registry: %s", message)
}
