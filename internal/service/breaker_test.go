package service

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCircuitBreakerLifecycle(t *testing.T) {
	now := time.Now()
	breaker := NewCircuitBreaker(2, time.Minute)
	breaker.now = func() time.Time { return now }
	failure := errors.New("service unavailable")
	calls := 0
	operation := func(context.Context) error { calls++; return failure }

	if err := breaker.Execute(context.Background(), operation); !errors.Is(err, failure) {
		t.Fatalf("first call error = %v", err)
	}
	if err := breaker.Execute(context.Background(), operation); !errors.Is(err, failure) {
		t.Fatalf("second call error = %v", err)
	}
	if err := breaker.Execute(context.Background(), operation); !errors.Is(err, ErrCircuitOpen) || calls != 2 {
		t.Fatalf("open breaker error = %v, calls = %d", err, calls)
	}

	now = now.Add(time.Minute)
	if err := breaker.Execute(context.Background(), func(context.Context) error { calls++; return nil }); err != nil {
		t.Fatalf("half-open probe error = %v", err)
	}
	if err := breaker.Execute(context.Background(), func(context.Context) error { calls++; return nil }); err != nil || calls != 4 {
		t.Fatalf("closed breaker error = %v, calls = %d", err, calls)
	}
}

func TestCircuitBreakerHalfOpenFailure(t *testing.T) {
	now := time.Now()
	breaker := NewCircuitBreaker(1, time.Second)
	breaker.now = func() time.Time { return now }
	failure := errors.New("failed")
	_ = breaker.Execute(context.Background(), func(context.Context) error { return failure })
	now = now.Add(time.Second)
	_ = breaker.Execute(context.Background(), func(context.Context) error { return failure })
	if err := breaker.Execute(context.Background(), func(context.Context) error { return nil }); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("expected reopened breaker, got %v", err)
	}
}
