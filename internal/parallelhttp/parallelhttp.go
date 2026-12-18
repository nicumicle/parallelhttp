package parallelhttp

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

var errCanceled = errors.New("canceled")

type ParallelHTTP struct {
	client *http.Client
}

type (
	// Result represents the outcome of a single HTTP request.
	Result struct {
		Requests []Call `json:"requests" yaml:"requests"`
		Stats    Stats  `json:"stats" yaml:"stats"`
	}

	Stats struct {
		StartTime time.Time `json:"start_time" yaml:"start_time"`
		EndTime   time.Time `json:"end_time" yaml:"end_time"`
		Duration  string    `json:"duration" yaml:"duration"`
		// RequestsPerSecond counts only the requests that got a response.
		RequestsPerSecond float64 `json:"requests_per_second" yaml:"requests_per_second"`
		SuccessCount      int     `json:"success_count" yaml:"success_count"`
		ErrorCount        int     `json:"error_count" yaml:"error_count"`
		// StatusCodes maps each received status code to its number of responses.
		StatusCodes map[int]int `json:"status_codes" yaml:"status_codes"`
		Latency     Latency     `json:"latency" yaml:"latency"`
	}
	Latency struct {
		Min string `json:"min" yaml:"min"`
		Avg string `json:"avg" yaml:"avg"`
		Max string `json:"max" yaml:"max"`
		P50 string `json:"p50" yaml:"p50"`
		P90 string `json:"p90" yaml:"p90"`
		P99 string `json:"p99" yaml:"p99"`
	}

	Call struct {
		Response     *Response `json:"response" yaml:"response"`
		Error        error     `json:"error" yaml:"error"`
		ErrorMessage *string   `json:"error_message" yaml:"error_message"`
	}
	Response struct {
		StatusCode int           `json:"status_code" yaml:"status_code"`
		Time       time.Time     `json:"time" yaml:"time"`
		Duration   time.Duration `json:"duration" yaml:"duration"`
		DurationH  string        `json:"duration_h" yaml:"duration_h"`
	}
)

func (c *Call) SetError(err error) {
	c.Error = err
	if err == nil {
		return
	}
	msg := err.Error()
	c.ErrorMessage = &msg
}

// Success reports whether the call got a response with a status code below 400.
func (c *Call) Success() bool {
	return c.Error == nil && c.Response != nil && c.Response.StatusCode < http.StatusBadRequest
}

func (r *Response) SetDuration(d time.Duration) {
	r.Duration = d
	r.DurationH = d.String()
}

type Input struct {
	Method   string
	Endpoint string
	Body     []byte
	Headers  map[string]string
	// Parallel is the maximum number of requests running at the same time.
	Parallel int
	// Requests is the total number of requests to send. 0 sends as many as Parallel.
	Requests int
	Duration time.Duration
	// Rate is the maximum number of requests started per second. 0 starts all of them at once.
	Rate int
}

func (i *Input) Validate() error {
	switch {
	case i.Endpoint == "":
		return errors.New("endpoint is required")
	case !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, strings.ToUpper(i.Method)):
		return errors.New("invalid value for method")
	case i.Parallel <= 0:
		return errors.New("invalid value for parallel")
	case i.Requests < 0:
		return errors.New("invalid value for requests")
	case i.Duration < 0*time.Second:
		return errors.New("invalid value for duration")
	case i.Rate < 0:
		return errors.New("invalid value for rate")
	default:
		return nil
	}
}

func New(timeout time.Duration) *ParallelHTTP {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// The defaults keep only 2 idle connections per host, most requests would have to reconnect.
	transport.MaxIdleConns = 0
	transport.MaxIdleConnsPerHost = math.MaxInt

	return &ParallelHTTP{
		client: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
	}
}

// Run sends input.Requests requests to the given endpoint, at most input.Parallel at the same time.
func (p *ParallelHTTP) Run(ctx context.Context, input Input) (Result, error) {
	result := Result{
		Requests: make([]Call, 0),
		Stats: Stats{
			StartTime: time.Now(),
		},
	}
	if p.client.Timeout < 0 {
		return result, errors.New("invalid value for timeout")
	}
	if err := input.Validate(); err != nil {
		return result, err
	}

	if input.Duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, input.Duration)
		defer cancel()
	}

	defer p.client.CloseIdleConnections()

	var wg sync.WaitGroup
	total := cmp.Or(input.Requests, input.Parallel)
	calls := make(chan Call, total)
	slots := make(chan struct{}, input.Parallel)
	next := result.Stats.StartTime

	for range total {
		if input.Rate > 0 {
			waitUntil(ctx, next)
		}
		select {
		case slots <- struct{}{}:
		default:
			// All slots are busy. Restart the schedule after the wait, so late requests do not start in a burst.
			slots <- struct{}{}
			next = time.Now()
		}
		if input.Rate > 0 {
			next = next.Add(time.Second / time.Duration(input.Rate))
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			calls <- p.process(ctx, input)
			<-slots
		}()
	}

	wg.Wait()
	result.Stats.EndTime = time.Now()
	close(calls)

	for c := range calls {
		result.Requests = append(result.Requests, c)
	}

	result.Stats = summarize(result.Stats, result.Requests)

	return result, nil
}

// waitUntil blocks until t, or until ctx is done.
func waitUntil(ctx context.Context, t time.Time) {
	timer := time.NewTimer(time.Until(t))
	defer timer.Stop()

	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// summarize returns stats with everything that is calculated from the calls filled in.
func summarize(stats Stats, calls []Call) Stats {
	elapsed := stats.EndTime.Sub(stats.StartTime)
	stats.Duration = elapsed.String()
	stats.Latency = latency(calls)
	stats.StatusCodes = map[int]int{}

	responses := 0
	for _, c := range calls {
		if c.Success() {
			stats.SuccessCount++
		} else {
			stats.ErrorCount++
		}
		if c.Error == nil && c.Response != nil {
			responses++
			stats.StatusCodes[c.Response.StatusCode]++
		}
	}
	if elapsed > 0 {
		stats.RequestsPerSecond = float64(responses) / elapsed.Seconds()
	}

	return stats
}

func (p *ParallelHTTP) process(ctx context.Context, input Input) Call {
	reqBody := io.Reader(nil)
	if input.Body != nil {
		reqBody = bytes.NewReader(input.Body)
	}

	req, err := http.NewRequestWithContext(ctx, input.Method, input.Endpoint, reqBody)
	if err != nil {
		msg := err.Error()
		return Call{
			Error:        err,
			ErrorMessage: &msg,
		}
	}
	if input.Headers != nil {
		for key, value := range input.Headers {
			// net/http ignores a Host entry in Header and only sends req.Host.
			if strings.EqualFold(key, "Host") {
				req.Host = value
				continue
			}
			req.Header.Set(key, value)
		}
	}

	call := Call{
		Response: &Response{
			Time: time.Now(),
		},
	}
	statusCode, err := p.send(req)
	duration := time.Since(call.Response.Time)

	if ctx.Err() != nil {
		call.SetError(errCanceled)
		return call
	}

	if err != nil {
		parsedErr := parseError(err)
		call.SetError(parsedErr)
		return call
	}

	call.Response.SetDuration(duration)
	call.Response.StatusCode = statusCode

	return call
}

// send does the request and reads the whole response, which also lets the connection be reused.
func (p *ParallelHTTP) send(req *http.Request) (int, error) {
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return 0, err
	}

	return resp.StatusCode, nil
}

func parseError(err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) {
		if strings.Contains(err.Error(), "no such host") {
			return errors.New("host not found")
		}
		if strings.Contains(err.Error(), "connection refused") {
			return errors.New("connection refused. The server may be down")
		}
		if netErr.Timeout() {
			return errors.New("request timed out")
		}
	}

	return err
}

func latency(calls []Call) Latency {
	data := make([]time.Duration, 0, len(calls))
	for _, c := range calls {
		if c.Error != nil || c.Response == nil || c.Response.Duration == 0 {
			continue
		}
		data = append(data, c.Response.Duration)
	}

	slices.Sort(data)

	n := len(data)
	if n == 0 {
		return Latency{
			Min: "0s",
			Avg: "0s",
			Max: "0s",
			P50: "0s",
			P90: "0s",
			P99: "0s",
		}
	}

	// helper to compute percentile index
	percentile := func(p float64) time.Duration {
		idx := max(int(math.Ceil(p*float64(n)))-1, 0)
		if idx >= n {
			idx = n - 1
		}
		return data[idx]
	}

	var total time.Duration
	for _, d := range data {
		total += d
	}

	return Latency{
		Min: data[0].String(),
		Avg: (total / time.Duration(n)).String(),
		Max: data[n-1].String(),
		P50: percentile(0.50).String(),
		P90: percentile(0.90).String(),
		P99: percentile(0.99).String(),
	}
}
