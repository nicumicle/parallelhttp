package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHandlerParallelRate(t *testing.T) {
	t.Parallel()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer target.Close()

	// The run takes longer than the server timeouts, the results must still arrive.
	srv := httptest.NewUnstartedServer(NewAPI())
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Config.WriteTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()

	run := func(t *testing.T, rate int) *http.Response {
		t.Helper()
		body := fmt.Sprintf(`{"method":"GET","endpoint":%q,"parallel":3,"requests":6,"request_timeout":5000,"rate":%d}`, target.URL, rate)
		resp, err := http.Post(srv.URL+"/run", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })

		return resp
	}

	t.Run("requests are spaced out", func(t *testing.T) {
		start := time.Now()
		resp := run(t, 10)

		var payload ResponsePayload
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		// The 6th request starts after 5 intervals of 100ms.
		if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
			t.Errorf("rate was ignored, took %s", elapsed)
		}
		if payload.Summary.SuccessCount != 6 {
			t.Errorf("expected 6 successful requests, got %+v", payload.Summary)
		}
	})

	t.Run("negative rate is rejected", func(t *testing.T) {
		if resp := run(t, -1); resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("expected 422, got %d", resp.StatusCode)
		}
	})
}
