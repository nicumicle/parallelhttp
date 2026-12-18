package parallelhttp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// ==================== Input.Validate ====================

func TestInputValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   Input
		wantErr bool
	}{
		{
			name:    "valid GET",
			input:   Input{Method: "GET", Endpoint: "http://example.com", Parallel: 1},
			wantErr: false,
		},
		{
			name:    "method case insensitive",
			input:   Input{Method: "get", Endpoint: "http://example.com", Parallel: 1},
			wantErr: false,
		},
		{
			name:    "valid POST",
			input:   Input{Method: "POST", Endpoint: "http://example.com", Parallel: 1},
			wantErr: false,
		},
		{
			name:    "valid PUT",
			input:   Input{Method: "PUT", Endpoint: "http://example.com", Parallel: 1},
			wantErr: false,
		},
		{
			name:    "valid PATCH",
			input:   Input{Method: "PATCH", Endpoint: "http://example.com", Parallel: 1},
			wantErr: false,
		},
		{
			name:    "valid DELETE",
			input:   Input{Method: "DELETE", Endpoint: "http://example.com", Parallel: 1},
			wantErr: false,
		},
		{
			name:    "missing endpoint",
			input:   Input{Method: "GET", Endpoint: "", Parallel: 1},
			wantErr: true,
		},
		{
			name:    "invalid method",
			input:   Input{Method: "CONNECT", Endpoint: "http://example.com", Parallel: 1},
			wantErr: true,
		},
		{
			name:    "parallel zero",
			input:   Input{Method: "GET", Endpoint: "http://example.com", Parallel: 0},
			wantErr: true,
		},
		{
			name:    "parallel negative",
			input:   Input{Method: "GET", Endpoint: "http://example.com", Parallel: -1},
			wantErr: true,
		},
		{
			name:    "negative duration",
			input:   Input{Method: "GET", Endpoint: "http://example.com", Parallel: 1, Duration: -1 * time.Second},
			wantErr: true,
		},
		{
			name:    "negative requests",
			input:   Input{Method: "GET", Endpoint: "http://example.com", Parallel: 1, Requests: -1},
			wantErr: true,
		},
		{
			name:    "negative rate",
			input:   Input{Method: "GET", Endpoint: "http://example.com", Parallel: 1, Rate: -1},
			wantErr: true,
		},
		{
			name:    "zero duration is valid",
			input:   Input{Method: "GET", Endpoint: "http://example.com", Parallel: 1, Duration: 0},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.input.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// ==================== latency ====================

func TestLatency(t *testing.T) {
	t.Parallel()

	t.Run("empty returns zeros", func(t *testing.T) {
		t.Parallel()
		l := latency([]Call{})
		if l.P50 != "0s" || l.P90 != "0s" || l.P99 != "0s" {
			t.Errorf("expected all 0s, got %+v", l)
		}
	})

	t.Run("calls with errors are excluded", func(t *testing.T) {
		t.Parallel()
		msg := "err"
		calls := []Call{
			{Error: errors.New("err"), ErrorMessage: &msg},
			{Error: errors.New("err"), ErrorMessage: &msg},
		}
		l := latency(calls)
		if l.P50 != "0s" || l.P90 != "0s" || l.P99 != "0s" {
			t.Errorf("expected all 0s for error-only calls, got %+v", l)
		}
	})

	t.Run("nil response excluded", func(t *testing.T) {
		t.Parallel()
		calls := []Call{{Response: nil}}
		l := latency(calls)
		if l.P50 != "0s" {
			t.Errorf("expected 0s for nil response, got %s", l.P50)
		}
	})

	t.Run("zero duration excluded", func(t *testing.T) {
		t.Parallel()
		calls := []Call{{Response: &Response{Duration: 0}}}
		l := latency(calls)
		if l.P50 != "0s" {
			t.Errorf("expected 0s for zero-duration response, got %s", l.P50)
		}
	})

	t.Run("single call", func(t *testing.T) {
		t.Parallel()
		d := 100 * time.Millisecond
		calls := []Call{{Response: &Response{Duration: d}}}
		l := latency(calls)
		if l.P50 != d.String() {
			t.Errorf("P50: expected %s, got %s", d.String(), l.P50)
		}
		if l.P99 != d.String() {
			t.Errorf("P99: expected %s, got %s", d.String(), l.P99)
		}
	})

	t.Run("multiple calls ordered correctly", func(t *testing.T) {
		t.Parallel()
		calls := []Call{
			{Response: &Response{Duration: 500 * time.Millisecond}},
			{Response: &Response{Duration: 100 * time.Millisecond}},
			{Response: &Response{Duration: 300 * time.Millisecond}},
			{Response: &Response{Duration: 200 * time.Millisecond}},
			{Response: &Response{Duration: 400 * time.Millisecond}},
		}
		l := latency(calls)
		// P50 of [100,200,300,400,500] = 300ms
		if l.P50 != (300 * time.Millisecond).String() {
			t.Errorf("P50: expected 300ms, got %s", l.P50)
		}
		if l.Min != "100ms" || l.Avg != "300ms" || l.Max != "500ms" {
			t.Errorf("unexpected min/avg/max: %+v", l)
		}
		// P99 should be 500ms
		if l.P99 != (500 * time.Millisecond).String() {
			t.Errorf("P99: expected 500ms, got %s", l.P99)
		}
	})
}

// ==================== summarize ====================

func TestSummarize(t *testing.T) {
	t.Parallel()

	start := time.Now()
	stats := summarize(Stats{StartTime: start, EndTime: start.Add(2 * time.Second)}, []Call{
		{Response: &Response{StatusCode: 200, Duration: time.Second}},
		{Response: &Response{StatusCode: 200, Duration: time.Second}},
		{Response: &Response{StatusCode: 404, Duration: time.Second}},
		{Response: &Response{}, Error: errCanceled},
	})

	if stats.SuccessCount != 2 || stats.ErrorCount != 2 {
		t.Errorf("success/error = %d/%d, want 2/2", stats.SuccessCount, stats.ErrorCount)
	}
	if len(stats.StatusCodes) != 2 || stats.StatusCodes[200] != 2 || stats.StatusCodes[404] != 1 {
		t.Errorf("unexpected status codes: %v", stats.StatusCodes)
	}
	if stats.RequestsPerSecond != 1.5 {
		t.Errorf("requests per second = %v, want 1.5", stats.RequestsPerSecond)
	}
}

// ==================== parseError ====================

type mockNetError struct {
	msg     string
	timeout bool
}

func (e *mockNetError) Error() string   { return e.msg }
func (e *mockNetError) Timeout() bool   { return e.timeout }
func (e *mockNetError) Temporary() bool { return false }

var _ net.Error = (*mockNetError)(nil)

func TestParseError(t *testing.T) {
	t.Parallel()

	t.Run("no such host", func(t *testing.T) {
		t.Parallel()
		err := parseError(&mockNetError{msg: "dial tcp: no such host"})
		if err.Error() != "host not found" {
			t.Errorf("expected 'host not found', got %q", err.Error())
		}
	})

	t.Run("connection refused", func(t *testing.T) {
		t.Parallel()
		err := parseError(&mockNetError{msg: "dial tcp: connection refused"})
		if err.Error() != "connection refused. The server may be down" {
			t.Errorf("unexpected message: %q", err.Error())
		}
	})

	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		err := parseError(&mockNetError{msg: "i/o timeout", timeout: true})
		if err.Error() != "request timed out" {
			t.Errorf("expected 'request timed out', got %q", err.Error())
		}
	})

	t.Run("non-net error passed through unchanged", func(t *testing.T) {
		t.Parallel()
		original := errors.New("some other error")
		err := parseError(original)
		if !errors.Is(err, original) {
			t.Errorf("expected original error to pass through, got %v", err)
		}
	})
}

// ==================== Run ====================

func TestRun(t *testing.T) {
	t.Parallel()

	t.Run("parallel requests succeed", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		p := New(5 * time.Second)
		result, err := p.Run(context.Background(), Input{
			Method:   "GET",
			Endpoint: srv.URL,
			Parallel: 5,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result.Requests) != 5 {
			t.Errorf("expected 5 requests, got %d", len(result.Requests))
		}
		for i, r := range result.Requests {
			if r.Error != nil {
				t.Errorf("request %d: unexpected error: %v", i, r.Error)
			}
			if r.Response == nil {
				t.Errorf("request %d: expected response, got nil", i)
			} else if r.Response.StatusCode != http.StatusOK {
				t.Errorf("request %d: expected 200, got %d", i, r.Response.StatusCode)
			}
		}
	})

	t.Run("headers are sent", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Test") != "abc" || r.Host != "custom.example" {
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer srv.Close()

		result, err := New(5*time.Second).Run(context.Background(), Input{
			Method:   "GET",
			Endpoint: srv.URL,
			Parallel: 1,
			Headers:  map[string]string{"X-Test": "abc", "Host": "custom.example"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := result.Requests[0].Response.StatusCode; got != http.StatusOK {
			t.Errorf("headers not received, got status %d", got)
		}
	})

	t.Run("body is sent with every request", func(t *testing.T) {
		t.Parallel()
		const body = `{"name":"test"}`
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, err := io.ReadAll(r.Body)
			if err != nil || string(got) != body {
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer srv.Close()

		result, err := New(5*time.Second).Run(context.Background(), Input{
			Method:   "POST",
			Endpoint: srv.URL,
			Parallel: 3,
			Body:     []byte(body),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for i, r := range result.Requests {
			if r.Response.StatusCode != http.StatusOK {
				t.Errorf("request %d: body not received, got status %d", i, r.Response.StatusCode)
			}
		}
	})

	t.Run("parallel limits the running requests and connections are reused", func(t *testing.T) {
		t.Parallel()
		var running, peak, connections atomic.Int64
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			now := running.Add(1)
			defer running.Add(-1)
			for old := peak.Load(); now > old && !peak.CompareAndSwap(old, now); old = peak.Load() {
			}
			time.Sleep(10 * time.Millisecond)
			_, _ = w.Write([]byte("body"))
		}))
		srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				connections.Add(1)
			}
		}
		srv.Start()
		defer srv.Close()

		result, err := New(5*time.Second).Run(context.Background(), Input{
			Method: "GET", Endpoint: srv.URL, Parallel: 5, Requests: 50,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result.Requests) != 50 || result.Stats.SuccessCount != 50 {
			t.Errorf("expected 50 successful requests, got %+v", result.Stats)
		}
		if peak.Load() != 5 {
			t.Errorf("expected 5 requests at the same time, got %d", peak.Load())
		}
		// A few extra connections can be opened while another one is being returned to the pool.
		if connections.Load() > 15 {
			t.Errorf("connections are not reused, got %d for 50 requests", connections.Load())
		}
	})

	t.Run("rate does not burst after all slots were busy", func(t *testing.T) {
		t.Parallel()
		var count atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if count.Add(1) == 1 {
				time.Sleep(300 * time.Millisecond)
			}
		}))
		defer srv.Close()

		start := time.Now()
		_, err := New(5*time.Second).Run(context.Background(), Input{
			Method: "GET", Endpoint: srv.URL, Parallel: 1, Requests: 5, Rate: 20,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// 300ms for the slow request, then 3 intervals of 50ms between the other 4.
		if elapsed := time.Since(start); elapsed < 450*time.Millisecond {
			t.Errorf("late requests were sent in a burst, took %s", elapsed)
		}
	})

	t.Run("duration includes the response body", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = http.NewResponseController(w).Flush()
			time.Sleep(100 * time.Millisecond)
			_, _ = w.Write([]byte("body"))
		}))
		defer srv.Close()

		result, err := New(5*time.Second).Run(context.Background(), Input{Method: "GET", Endpoint: srv.URL, Parallel: 1})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := result.Requests[0].Response.Duration; got < 100*time.Millisecond {
			t.Errorf("body was not measured, got %s", got)
		}
	})

	t.Run("rate spaces out requests", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer srv.Close()

		start := time.Now()
		_, err := New(5*time.Second).Run(context.Background(), Input{
			Method: "GET", Endpoint: srv.URL, Parallel: 5, Rate: 20,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// The 5th request starts after 4 intervals of 50ms.
		if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
			t.Errorf("requests were not rate limited, took %s", elapsed)
		}
	})

	t.Run("duration limits a rate limited run", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer srv.Close()

		start := time.Now()
		result, err := New(5*time.Second).Run(context.Background(), Input{
			Method: "GET", Endpoint: srv.URL, Parallel: 10, Rate: 1, Duration: 300 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("duration was ignored, took %s", elapsed)
		}
		if len(result.Requests) != 10 || result.Stats.SuccessCount != 1 || result.Stats.ErrorCount != 9 {
			t.Errorf("expected 1 success and 9 canceled, got %+v", result.Stats)
		}
	})

	t.Run("stats populated", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		p := New(5 * time.Second)
		result, err := p.Run(context.Background(), Input{
			Method:   "GET",
			Endpoint: srv.URL,
			Parallel: 3,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.Stats.StartTime.IsZero() {
			t.Error("StartTime should not be zero")
		}
		if result.Stats.EndTime.IsZero() {
			t.Error("EndTime should not be zero")
		}
		if result.Stats.Duration == "" {
			t.Error("Duration should not be empty")
		}
	})

	t.Run("empty input returns error", func(t *testing.T) {
		t.Parallel()
		p := New(5 * time.Second)
		_, err := p.Run(context.Background(), Input{})
		if err == nil {
			t.Error("expected validation error for empty input")
		}
	})

	t.Run("negative timeout returns error", func(t *testing.T) {
		t.Parallel()
		p := New(-1)
		_, err := p.Run(context.Background(), Input{
			Method:   "GET",
			Endpoint: "http://example.com",
			Parallel: 1,
		})
		if err == nil {
			t.Error("expected error for negative timeout")
		}
	})

	t.Run("unreachable host sets error on call", func(t *testing.T) {
		t.Parallel()
		p := New(2 * time.Second)
		result, err := p.Run(context.Background(), Input{
			Method:   "GET",
			Endpoint: "http://this-host-does-not-exist.invalid",
			Parallel: 1,
		})
		if err != nil {
			t.Fatalf("Run itself should not error, got: %v", err)
		}
		if len(result.Requests) != 1 {
			t.Fatalf("expected 1 call, got %d", len(result.Requests))
		}
		if result.Requests[0].Error == nil {
			t.Error("expected call error for unreachable host")
		}
	})

	t.Run("canceled context marks calls as canceled", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(500 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // cancel immediately

		p := New(5 * time.Second)
		result, err := p.Run(ctx, Input{
			Method:   "GET",
			Endpoint: srv.URL,
			Parallel: 1,
		})
		if err != nil {
			t.Fatalf("Run should not return error: %v", err)
		}
		if len(result.Requests) != 1 {
			t.Fatalf("expected 1 call, got %d", len(result.Requests))
		}
		if result.Requests[0].Error == nil {
			t.Error("expected canceled error on call")
		}
	})
}

// ==================== Call helpers ====================

func TestCallSetError(t *testing.T) {
	t.Parallel()

	t.Run("nil error clears message", func(t *testing.T) {
		t.Parallel()
		c := Call{}
		c.SetError(nil)
		if c.Error != nil || c.ErrorMessage != nil {
			t.Error("expected nil error and nil message")
		}
	})

	t.Run("non-nil error sets message", func(t *testing.T) {
		t.Parallel()
		c := Call{}
		c.SetError(errors.New("boom"))
		if c.Error == nil {
			t.Error("expected error set")
		}
		if c.ErrorMessage == nil || *c.ErrorMessage != "boom" {
			t.Error("expected error message 'boom'")
		}
	})
}

func TestResponseSetDuration(t *testing.T) {
	t.Parallel()

	d := 123 * time.Millisecond
	r := Response{}
	r.SetDuration(d)

	if r.Duration != d {
		t.Errorf("Duration: expected %v, got %v", d, r.Duration)
	}
	if r.DurationH != d.String() {
		t.Errorf("DurationH: expected %s, got %s", d.String(), r.DurationH)
	}
}
