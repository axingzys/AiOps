// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestExecutorRegistryFailsClosed(t *testing.T) {
	registry := NewExecutorRegistry()
	if _, err := registry.Resolve("install"); !errors.Is(err, ErrUnsupportedAction) {
		t.Fatalf("Resolve() error = %v, want ErrUnsupportedAction", err)
	}

	executor := &fakeExecutor{}
	if err := registry.Register("install", executor); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	got, err := registry.Resolve("install")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got != executor {
		t.Fatal("Resolve() returned a different executor")
	}
	if err := registry.Register("install", executor); err == nil {
		t.Fatal("duplicate Register() unexpectedly succeeded")
	}
	if err := registry.Register("", executor); err == nil {
		t.Fatal("empty action Register() unexpectedly succeeded")
	}
	if err := registry.Register("upgrade", nil); err == nil {
		t.Fatal("nil executor Register() unexpectedly succeeded")
	}
}

func TestExecutorRegistryConcurrentAccess(t *testing.T) {
	registry := NewExecutorRegistry()
	const registrations = 128

	var wait sync.WaitGroup
	errorsSeen := make(chan error, registrations*2)
	for index := 0; index < registrations; index++ {
		index := index
		wait.Add(1)
		go func() {
			defer wait.Done()
			action := fmt.Sprintf("action-%03d", index)
			if err := registry.Register(action, &fakeExecutor{}); err != nil {
				errorsSeen <- err
				return
			}
			if _, err := registry.Resolve(action); err != nil {
				errorsSeen <- err
			}
		}()
	}
	for index := 0; index < registrations; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := registry.Resolve("not-registered")
			if !errors.Is(err, ErrUnsupportedAction) {
				errorsSeen <- fmt.Errorf("unexpected fail-closed error: %w", err)
			}
		}()
	}
	wait.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		t.Errorf("concurrent registry operation failed: %v", err)
	}
}
