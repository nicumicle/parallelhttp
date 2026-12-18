package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v2"

	"github.com/nicumicle/parallel/internal/api"
	"github.com/nicumicle/parallel/internal/parallelhttp"
)

// options holds the parsed command line.
type options struct {
	input   parallelhttp.Input
	timeout time.Duration
	format  string
	serve   bool
	port    int

	failOnError bool
	maxP99      time.Duration
}

func main() {
	ctx := context.Background()

	opts, err := parseArgs(flag.NewFlagSet(os.Args[0], flag.ExitOnError), os.Args[1:])
	if err != nil {
		log.Fatalf("[ERROR]: %s\n", err.Error())
	}

	// HTTP Server
	if opts.serve {
		if err := runHTTP(ctx, opts.port); err != nil {
			log.Fatalf("Error: %s", err.Error())
		}

		return
	}

	p := parallelhttp.New(opts.timeout)

	r, err := p.Run(ctx, opts.input)
	if err != nil {
		log.Fatalf("[ERROR]: %s\n", err.Error())
	}

	switch opts.format {
	case "yaml":

		resultYaml, err := yaml.Marshal(r)
		if err != nil {
			log.Fatalf("marshal error: %s", err.Error())
		}

		fmt.Println(string(resultYaml))
	case "text":
		fmt.Println("Results:")
		fmt.Printf("\r %3s. %20s %25s %20s %15s \n ", "#", "Time", "Status Code", "Duration", "Error")
		for i, result := range r.Requests {
			statusCode := "-"
			duration := "-"
			callTime := "-"
			errorMessage := ""
			if result.Response != nil {
				statusCode = fmt.Sprintf("%d", result.Response.StatusCode)
				duration = result.Response.Duration.String()
				callTime = result.Response.Time.Format(time.RFC3339Nano)
			}
			if result.ErrorMessage != nil {
				errorMessage = *result.ErrorMessage
				statusCode = "-"
				duration = "-"
			}
			fmt.Printf("\r %3.d. %35s %6s %25s %15s \n ", i+1, callTime, statusCode, duration, errorMessage)
		}
		fmt.Println()
		fmt.Println("Stats:")
		fmt.Println(" ", "Start Time:", r.Stats.StartTime.Format(time.RFC3339Nano))
		fmt.Println(" ", "End Time:", r.Stats.EndTime.Format(time.RFC3339Nano))
		fmt.Println(" ", "Total Duration: ", r.Stats.Duration)
		fmt.Printf("  Requests/sec: %.2f\n", r.Stats.RequestsPerSecond)
		fmt.Println(" ", "Success:", r.Stats.SuccessCount)
		fmt.Println(" ", "Errors:", r.Stats.ErrorCount)
		fmt.Println("Status codes:")
		for _, code := range slices.Sorted(maps.Keys(r.Stats.StatusCodes)) {
			fmt.Printf("  %d: %d\n", code, r.Stats.StatusCodes[code])
		}
		fmt.Println("Latency:")
		fmt.Println(" ", "Min", r.Stats.Latency.Min)
		fmt.Println(" ", "Avg", r.Stats.Latency.Avg)
		fmt.Println(" ", "Max", r.Stats.Latency.Max)
		fmt.Println(" ", "P50", r.Stats.Latency.P50)
		fmt.Println(" ", "P90", r.Stats.Latency.P90)
		fmt.Println(" ", "P99", r.Stats.Latency.P99)
	default:
		result, err := json.Marshal(r)
		if err != nil {
			log.Fatalf("marshal error: %s", err.Error())
		}

		fmt.Println(string(result))
	}

	if err := checkResult(r, opts.failOnError, opts.maxP99); err != nil {
		log.Fatalf("[FAILED]: %s\n", err.Error())
	}
}

// checkResult returns an error when the result breaks one of the enabled limits.
func checkResult(r parallelhttp.Result, failOnError bool, maxP99 time.Duration) error {
	total := len(r.Requests)
	if failOnError && r.Stats.ErrorCount > 0 {
		return fmt.Errorf("%d of %d requests failed", r.Stats.ErrorCount, total)
	}
	if maxP99 == 0 {
		return nil
	}

	// Stats.Latency ignores requests without a response. Here they count as too slow,
	// otherwise a server that times out would pass.
	slow := 0
	for _, c := range r.Requests {
		if c.Error != nil || c.Response == nil || c.Response.Duration > maxP99 {
			slow++
		}
	}
	if slow > total/100 {
		return fmt.Errorf("p99 latency is above %s: %d of %d requests were slower or got no response", maxP99, slow, total)
	}

	return nil
}

// parseArgs reads the command line. Flags that exist in curl behave like they do in curl.
func parseArgs(fs *flag.FlagSet, args []string) (options, error) {
	var (
		opts           options
		body, bodyFile string
		data           []string
	)
	headers := map[string]string{}

	fs.StringVar(&opts.input.Endpoint, "endpoint", "", "Request endpoint to be called.")
	fs.StringVar(&opts.input.Endpoint, "url", "", "Same as -endpoint. The URL can also be given without a flag.")
	for _, name := range []string{"method", "request", "X"} {
		fs.StringVar(&opts.input.Method, name, "", "Request Method. Default GET, or POST when -data is used.")
	}
	for _, name := range []string{"header", "H"} {
		fs.Func(name, "Request header as \"Name: value\". Can be repeated.", func(raw string) error {
			key, value, err := parseHeader(raw)
			if err != nil {
				return err
			}
			headers[key] = value

			return nil
		})
	}
	fs.StringVar(&body, "body", "", "Request body. Set the Content-Type with -header.")
	fs.StringVar(&bodyFile, "body-file", "", "Read the request body from a file. Can not be combined with -body.")
	addData := func(read func(string) (string, error)) func(string) error {
		return func(raw string) error {
			value, err := read(raw)
			if err != nil {
				return err
			}
			data = append(data, value)

			return nil
		}
	}
	for _, name := range []string{"data", "d"} {
		fs.Func(name, "Form data to send with POST. Use @file to read a file without newlines, @- for stdin. Can be repeated.",
			addData(readDataText))
	}
	fs.Func("data-binary", "Same as -data, but files are sent unchanged.", addData(readData))
	fs.Func("data-raw", "Same as -data, but @ has no special meaning.",
		addData(func(raw string) (string, error) { return raw, nil }))
	for _, name := range []string{"requests", "n"} {
		fs.IntVar(&opts.input.Requests, name, 0, "Total number of requests to send. Default 0, same as -parallel.")
	}
	fs.IntVar(&opts.input.Parallel, "parallel", 1, "Max number of requests running at the same time. Default 1.")
	fs.DurationVar(&opts.input.Duration, "duration", 0,
		"Max duration for all calls. Example: 0->no limit, 1ms, 1s, 10m. Default 0.")
	fs.DurationVar(&opts.timeout, "timeout", 10*time.Second, "Request timeout. Default 10s")
	for _, name := range []string{"max-time", "m"} {
		fs.Func(name, "Request timeout in seconds. Example: 2.5", func(raw string) error {
			seconds, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				return errors.New("expected a number of seconds")
			}
			opts.timeout = time.Duration(seconds * float64(time.Second))

			return nil
		})
	}
	fs.IntVar(&opts.input.Rate, "rate", 0, "Max number of requests started per second. Default 0, no limit.")
	for _, name := range []string{"fail-on-error", "fail", "f"} {
		fs.BoolVar(&opts.failOnError, name, false, "Exit with code 1 if a request gets no response or a status code of 400 or above.")
	}
	fs.DurationVar(&opts.maxP99, "max-p99", 0, "Exit with code 1 if the P99 latency is above this value. Example: 500ms.")
	fs.BoolVar(&opts.serve, "serve", false, "Starts the HTTP server.")
	fs.IntVar(&opts.port, "port", 8080, "HTTP server port. Default 8080.")
	fs.StringVar(&opts.format, "format", "json", "Response format. One of: text, yaml, json. Default json.")

	// The flag package stops at the first non-flag argument, curl allows the URL anywhere.
	for {
		if err := fs.Parse(args); err != nil {
			return options{}, err
		}
		if fs.NArg() == 0 {
			break
		}
		if opts.input.Endpoint != "" {
			return options{}, fmt.Errorf("unexpected argument %q: only one URL is supported", fs.Arg(0))
		}
		opts.input.Endpoint = fs.Arg(0)
		args = fs.Args()[1:]
	}

	if opts.maxP99 < 0 {
		return options{}, errors.New("invalid value for max-p99")
	}

	opts.input.Headers = headers
	if data == nil {
		requestBody, err := readBody(body, bodyFile)
		if err != nil {
			return options{}, err
		}
		opts.input.Body = requestBody
		opts.input.Method = strings.ToUpper(cmp.Or(opts.input.Method, http.MethodGet))

		return opts, nil
	}

	if body != "" || bodyFile != "" {
		return options{}, errors.New("data can not be combined with body or body-file")
	}
	opts.input.Body = []byte(strings.Join(data, "&"))
	opts.input.Method = strings.ToUpper(cmp.Or(opts.input.Method, http.MethodPost))
	if _, ok := headers["Content-Type"]; !ok {
		headers["Content-Type"] = "application/x-www-form-urlencoded"
	}

	return opts, nil
}

// readData returns the value itself, or the content of the file for "@file" and of stdin for "@-".
func readData(raw string) (string, error) {
	file, isFile := strings.CutPrefix(raw, "@")
	if !isFile {
		return raw, nil
	}
	if file == "-" {
		content, err := io.ReadAll(os.Stdin)
		return string(content), err
	}

	content, err := os.ReadFile(file)

	return string(content), err
}

// readDataText works like readData, but removes newlines and null bytes from files, as curl does for -d.
func readDataText(raw string) (string, error) {
	content, err := readData(raw)
	if err != nil || !strings.HasPrefix(raw, "@") {
		return content, err
	}

	return strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(content), nil
}

// parseHeader splits a "Name: value" string into a canonical header name and its value.
func parseHeader(raw string) (string, string, error) {
	name, value, found := strings.Cut(raw, ":")
	name = strings.TrimSpace(name)
	if !found || name == "" {
		return "", "", errors.New("expected format \"Name: value\"")
	}

	return http.CanonicalHeaderKey(name), strings.TrimSpace(value), nil
}

// readBody returns the request body from the inline value or from the file, if one is given.
func readBody(body, file string) ([]byte, error) {
	if file == "" {
		return []byte(body), nil
	}
	if body != "" {
		return nil, errors.New("use either body or body-file, not both")
	}

	content, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read body file: %w", err)
	}

	return content, nil
}

func runHTTP(ctx context.Context, port int) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", port),
		BaseContext:  func(l net.Listener) context.Context { return ctx },
		ReadTimeout:  time.Second * 30,
		WriteTimeout: time.Second * 30,
		Handler:      api.NewAPI(),
	}

	srvErr := make(chan error, 1)
	go func() {
		log.Printf("Server started at: %d\n", port)
		srvErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-srvErr:
		return err
	case <-ctx.Done():
		stop()
	}

	return srv.Shutdown(context.Background())
}
