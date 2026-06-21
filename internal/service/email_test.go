package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPEmailNotifier(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request: %s, %s", r.Method, r.Header.Get("Content-Type"))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	notifier := NewHTTPEmailNotifier(server.URL, NewCircuitBreaker(2, time.Minute))
	if err := notifier.NotifyInvitation(context.Background(), 10, 20); err != nil || calls.Load() != 1 {
		t.Fatalf("NotifyInvitation() error = %v, calls = %d", err, calls.Load())
	}
}

func TestHTTPEmailNotifierOpensCircuit(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "failed", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	notifier := NewHTTPEmailNotifier(server.URL, NewCircuitBreaker(2, time.Minute))
	for range 3 {
		_ = notifier.NotifyInvitation(context.Background(), 10, 20)
	}
	if calls.Load() != 2 {
		t.Fatalf("HTTP calls = %d, want 2", calls.Load())
	}
}
