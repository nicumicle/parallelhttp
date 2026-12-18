package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nicumicle/parallel/internal/parallelhttp"
)

func TestParseHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		raw       string
		wantKey   string
		wantValue string
		wantErr   bool
	}{
		{name: "simple", raw: "Accept: text/html", wantKey: "Accept", wantValue: "text/html"},
		{name: "value contains colon", raw: "X-Url:http://a.b:80", wantKey: "X-Url", wantValue: "http://a.b:80"},
		{name: "key is canonicalized", raw: "x-api-key: abc", wantKey: "X-Api-Key", wantValue: "abc"},
		{name: "empty value", raw: "X-Empty:", wantKey: "X-Empty"},
		{name: "missing colon", raw: "Accept", wantErr: true},
		{name: "missing name", raw: ": value", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key, value, err := parseHeader(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseHeader() error = %v, wantErr %v", err, tt.wantErr)
			}
			if key != tt.wantKey || value != tt.wantValue {
				t.Errorf("got %q=%q, want %q=%q", key, value, tt.wantKey, tt.wantValue)
			}
		})
	}
}

func TestReadBody(t *testing.T) {
	t.Parallel()

	// Binary content and the trailing newline must be kept as is.
	const content = "a\x00\xff\n"
	file := filepath.Join(t.TempDir(), "body.bin")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		body    string
		file    string
		want    string
		wantErr bool
	}{
		{name: "none"},
		{name: "inline", body: "abc", want: "abc"},
		{name: "file", file: file, want: content},
		{name: "both", body: "abc", file: file, wantErr: true},
		{name: "missing file", file: file + ".missing", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := readBody(tt.body, tt.file)
			if (err != nil) != tt.wantErr {
				t.Fatalf("readBody() error = %v, wantErr %v", err, tt.wantErr)
			}
			if string(got) != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseArgs(t *testing.T) {
	t.Parallel()

	const (
		url  = "http://example.com"
		form = "application/x-www-form-urlencoded"
	)
	file := filepath.Join(t.TempDir(), "data.txt")
	if err := os.WriteFile(file, []byte("a\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		args        []string
		method      string
		body        string
		contentType string
		timeout     time.Duration
		requests    int
		wantErr     bool
	}{
		{name: "defaults", args: []string{"--endpoint", url}, method: "GET"},
		{name: "long names", args: []string{"--endpoint=" + url, "--method=put", "--body=x"}, method: "PUT", body: "x"},
		{name: "-X", args: []string{"--url", url, "-X", "DELETE"}, method: "DELETE"},
		{name: "--request", args: []string{"--request", "PATCH", url}, method: "PATCH"},
		{name: "flags after URL", args: []string{url, "-X", "PUT", "-H", "content-type: a/b"}, method: "PUT", contentType: "a/b"},
		{name: "-d implies POST", args: []string{url, "-d", "a=1", "--data", "b=2"}, method: "POST", body: "a=1&b=2", contentType: form},
		{name: "empty -d implies POST", args: []string{url, "-d", ""}, method: "POST", contentType: form},
		{
			name:   "-d keeps explicit method and type",
			args:   []string{"-X", "PUT", "-H", "Content-Type: a/b", "-d", "{}", url},
			method: "PUT", body: "{}", contentType: "a/b",
		},
		{name: "-d file", args: []string{url, "-d", "@" + file}, method: "POST", body: "ab", contentType: form},
		{name: "--data-binary file", args: []string{url, "--data-binary", "@" + file}, method: "POST", body: "a\nb\n", contentType: form},
		{name: "--data-raw", args: []string{url, "--data-raw", "@x"}, method: "POST", body: "@x", contentType: form},
		{name: "-m", args: []string{url, "-m", "2.5"}, method: "GET", timeout: 2500 * time.Millisecond},
		{name: "-n", args: []string{url, "-n", "100"}, method: "GET", requests: 100},
		{name: "-m with unit", args: []string{url, "-m", "5m"}, wantErr: true},
		{name: "negative max-p99", args: []string{url, "--max-p99=-1s"}, wantErr: true},
		{name: "two URLs", args: []string{url, url}, wantErr: true},
		{name: "data and body", args: []string{url, "-d", "a", "--body", "b"}, wantErr: true},
		{name: "missing data file", args: []string{url, "-d", "@" + file + ".missing"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			opts, err := parseArgs(fs, tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseArgs() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if opts.input.Endpoint != url || opts.input.Method != tt.method || string(opts.input.Body) != tt.body {
				t.Errorf("unexpected input: %+v", opts.input)
			}
			if got := opts.input.Headers["Content-Type"]; got != tt.contentType {
				t.Errorf("Content-Type = %q, want %q", got, tt.contentType)
			}
			if opts.input.Requests != tt.requests {
				t.Errorf("requests = %d, want %d", opts.input.Requests, tt.requests)
			}
			wantTimeout := tt.timeout
			if wantTimeout == 0 {
				wantTimeout = 10 * time.Second
			}
			if opts.timeout != wantTimeout {
				t.Errorf("timeout = %s, want %s", opts.timeout, wantTimeout)
			}
		})
	}
}

func TestCheckResult(t *testing.T) {
	t.Parallel()

	// 99 fast calls and the given one.
	result := func(last parallelhttp.Call, errorCount int) parallelhttp.Result {
		calls := []parallelhttp.Call{last}
		for range 99 {
			calls = append(calls, parallelhttp.Call{Response: &parallelhttp.Response{StatusCode: 200, Duration: time.Millisecond}})
		}
		return parallelhttp.Result{Requests: calls, Stats: parallelhttp.Stats{ErrorCount: errorCount}}
	}
	slow := parallelhttp.Call{Response: &parallelhttp.Response{StatusCode: 200, Duration: time.Second}}
	failed := parallelhttp.Call{Response: &parallelhttp.Response{}, Error: errors.New("timeout")}

	tests := []struct {
		name        string
		result      parallelhttp.Result
		failOnError bool
		maxP99      time.Duration
		wantErr     bool
	}{
		{name: "no limits", result: result(failed, 1)},
		{name: "errors", result: result(failed, 1), failOnError: true, wantErr: true},
		{name: "no errors", result: result(slow, 0), failOnError: true},
		{name: "1 percent slow is within p99", result: result(slow, 0), maxP99: 10 * time.Millisecond},
		{name: "all slow", result: result(slow, 0), maxP99: time.Microsecond, wantErr: true},
		{
			name:   "no response counts as slow",
			result: parallelhttp.Result{Requests: []parallelhttp.Call{failed}},
			maxP99: time.Second, wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := checkResult(tt.result, tt.failOnError, tt.maxP99); (err != nil) != tt.wantErr {
				t.Errorf("checkResult() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
