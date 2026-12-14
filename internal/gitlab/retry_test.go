package gitlab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func retryTestClient(t *testing.T, handler http.Handler, retries int, sleep func(context.Context, time.Duration) error) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	client, err := NewClient(ClientOptions{
		BaseURL:        srv.URL,
		Token:          "token",
		MaxRetries:     retries,
		RetryBaseDelay: time.Millisecond,
		Sleep:          sleep,
	})
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	return client, srv
}

func TestGetRetriesTemporaryStatuses(t *testing.T) {
	for _, firstStatus := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(http.StatusText(firstStatus), func(t *testing.T) {
			var calls atomic.Int32
			client, srv := retryTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) < 3 {
					if firstStatus == http.StatusTooManyRequests {
						w.Header().Set("Retry-After", "1")
					}
					w.WriteHeader(firstStatus)
					return
				}
				_ = json.NewEncoder(w).Encode(MergeRequest{IID: 42})
			}), 3, func(context.Context, time.Duration) error { return nil })
			defer srv.Close()
			if _, err := client.GetMergeRequest(context.Background(), "99", 42); err != nil {
				t.Fatalf("GET failed: %v", err)
			}
			if got := calls.Load(); got != 3 {
				t.Fatalf("request count = %d, want 3", got)
			}
		})
	}
}

func TestGetDoesNotRetryClientErrors(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls atomic.Int32
			client, srv := retryTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(status)
			}), 3, func(context.Context, time.Duration) error { return nil })
			defer srv.Close()
			if _, err := client.GetMergeRequest(context.Background(), "99", 42); err == nil {
				t.Fatal("expected API error")
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("request count = %d, want 1", got)
			}
		})
	}
}

func TestPostDoesNotRetry(t *testing.T) {
	var calls atomic.Int32
	client, srv := retryTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}), 3, func(context.Context, time.Duration) error { return nil })
	defer srv.Close()
	_, err := client.CreateNote(context.Background(), "99", 42, "comment")
	if err == nil {
		t.Fatal("expected API error")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("request count = %d, want 1", got)
	}
}

func TestGetRetryWaitHonorsContextCancellation(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	client, srv := retryTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}), 3, func(ctx context.Context, _ time.Duration) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	})
	defer srv.Close()
	_, err := client.GetMergeRequest(ctx, "99", 42)
	if err == nil || err != context.Canceled {
		t.Fatalf("error = %v, want context canceled", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("request count = %d, want 1", got)
	}
}
