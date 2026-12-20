package main

import (
	"context"
	"testing"
	"time"
)

func TestSharedShutdownDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	block := make(chan struct{})
	defer close(block)
	start := time.Now()
	if shutdownWithin(ctx, func() { <-block }) || time.Since(start) > time.Second {
		t.Fatal("blocked past shutdown deadline")
	}
	if !shutdownWithin(t.Context(), func() {}) {
		t.Fatal("normal shutdown timed out")
	}
}
