<div align="center">

# ParallelHTTP

**Send parallel HTTP requests. Measure latency. Stress-test your APIs.**

[![Go Version](https://img.shields.io/badge/go-1.24-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Docker Pulls](https://img.shields.io/docker/pulls/nicumicle/parallelhttp)](https://hub.docker.com/r/nicumicle/parallelhttp)
[![GitHub Release](https://img.shields.io/github/v/release/nicumicle/parallelhttp)](https://github.com/nicumicle/parallelhttp/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](./LICENSE)

![Screenshot](./screenshot.png)

</div>

---

## Overview

ParallelHTTP is a lightweight, zero-dependency tool for load testing and benchmarking HTTP APIs. Configure the number of concurrent requests, method, timeout, and duration — then get back structured results with latency percentiles and per-request status codes.

It ships as a single binary, a Docker image, and a Web UI — so you can use whichever fits your workflow.

---

## Features

| | |
|---|---|
| Parallel requests | Fire N requests simultaneously and collect every response |
| Latency percentiles | P50, P90, P99 aggregated across all requests |
| Multiple output formats | `json`, `yaml`, or `text` |
| Web UI | Visual interface for interactive testing in the browser |
| CLI | Scriptable, CI-friendly terminal usage |
| CSV export | Download results directly from the Web UI |
| Test endpoint | Built-in endpoint that returns random responses for trying things out |

---

## Quick Start

The fastest way to get up and running:

```bash
# Run the Web UI with Docker — no installation needed
docker run --rm -p 8080:8080 nicumicle/parallelhttp
```

Then open [http://localhost:8080](http://localhost:8080) in your browser.

---

## Installation

### Binary (Recommended)

Download the pre-built binary for your OS from the [Releases page](https://github.com/nicumicle/parallelhttp/releases).

**macOS / Linux:**
```bash
# Make it executable
chmod +x parallelhttp

# Confirm it works
./parallelhttp --help
```

**Windows:**

Download `parallelhttp.exe` and run it from Command Prompt or PowerShell:
```powershell
.\parallelhttp.exe --help
```

---

### Docker

```bash
docker run --rm -p 8080:8080 nicumicle/parallelhttp
```

---

### Build from Source

Requires [Go 1.24+](https://go.dev/dl/).

```bash
git clone https://github.com/nicumicle/parallelhttp.git
cd parallelhttp

# Build the binary
go build -o parallelhttp ./cmd/cli/main.go
```

---

## Usage

### Web UI

Start the server using any of the following methods:

```bash
# Using the binary
./parallelhttp --serve --port=8080

# Using Docker
docker run --rm -p 8080:8080 nicumicle/parallelhttp

# From source
go run cmd/service/main.go --port=8080
```

Open [http://localhost:8080](http://localhost:8080) in your browser.

**Results:**

![Results Screenshot](./screenshot-2.png)

---

### CLI

Run parallel requests directly from your terminal.

```bash
./parallelhttp \
  --endpoint=https://api.example.com/health \
  --parallel=10 \
  --method=GET \
  --header="Authorization: Bearer <token>" \
  --header="Accept: application/json" \
  --timeout=2s \
  --duration=30s \
  --format=json
```

Send a request body:

```bash
./parallelhttp \
  --endpoint=https://api.example.com/users \
  --method=POST \
  --header="Content-Type: application/json" \
  --body='{"name":"test"}'
```

Or read it from a file with `--body-file=payload.json`.

**Flags:**

| Flag | Required | Description | Default |
|------|----------|-------------|---------|
| `--endpoint` | Yes | Target URL | — |
| `--requests`, `-n` | No | Total number of requests to send | same as `--parallel` |
| `--parallel` | No | Max number of requests running at the same time | `1` |
| `--method` | No | HTTP method: `GET` `POST` `PUT` `PATCH` `DELETE` | `GET` |
| `--header` | No | Request header as `"Name: value"`. Repeat the flag for multiple headers | - |
| `--body` | No | Request body. Set its type with `--header="Content-Type: ..."` | - |
| `--body-file` | No | Read the request body from a file. Can not be combined with `--body` | - |
| `--timeout` | No | Per-request timeout (e.g. `500ms`, `2s`) | `10s` |
| `--duration` | No | Max duration of the whole run (e.g. `30s`, `5m`). Unfinished requests are canceled. `0` = unlimited | `0` |
| `--rate` | No | Max number of requests started per second. `0` = no limit | `0` |
| `--fail-on-error` | No | Exit with code `1` if a request gets no response or a status code of 400 or above | `false` |
| `--max-p99` | No | Exit with code `1` if the P99 latency is above this value (e.g. `500ms`). Requests without a response count as too slow | - |
| `--format` | No | Output format: `json` `yaml` `text` | `json` |
| `--serve` | No | Start the Web UI server | — |
| `--port` | No | Web UI server port | `8080` |

**Requests, parallel and rate:**

- `--requests` is **how many** requests are sent in total.
- `--parallel` is how many can run **at the same time**.
- `--rate` is how many can **start per second**.

| `--requests` | `--parallel` | `--rate` | What happens |
|--------------|--------------|----------|--------------|
| not set | `100` | `0` | 100 requests, all started at once |
| `1000` | `50` | `0` | 50 requests are kept running until all 1000 are sent |
| `1000` | `50` | `20` | 20 requests start every second for about 50 seconds, with never more than 50 running |

- For a sudden spike of traffic, set only `--parallel`.
- For constant load, add `--requests`.
- For a steady flow of traffic, add `--rate`. If the API is so slow that all `--parallel` slots are busy, requests start later than planned, so the real rate is lower. Check `requests_per_second` in the results.
- `--duration` stops the whole run. Requests that did not finish by then are reported as canceled and count as errors.

The Web UI has the same settings: **Total Requests**, **Parallel Calls**, **Rate Limit** and **Max Run Duration**.

**Use it as a CI check:**

Send 100 requests at 20 per second, and fail the job if any request fails or the P99 latency is above 500ms:

```bash
./parallelhttp \
  --endpoint=https://api.example.com/health \
  --requests=100 \
  --parallel=20 \
  --rate=20 \
  --fail-on-error \
  --max-p99=500ms
```

The results are still printed before the command exits with code `1`.

**curl-style flags:**

If you know curl, these work the same way, next to the flags above:

```bash
./parallelhttp https://api.example.com/users \
  -X PUT \
  -H "Content-Type: application/json" \
  -d '{"name":"test"}' \
  --parallel=10
```

| curl flag | Equivalent |
|-----------|------------|
| URL without a flag, `--url` | `--endpoint` |
| `-X`, `--request` | `--method` |
| `-H` | `--header` |
| `-d`, `--data` | `--body`, but defaults to `POST` and a form `Content-Type`. `@file` reads a file without newlines, `@-` reads stdin. Repeated values are joined with `&` |
| `--data-binary` | Like `--data`, but files are sent unchanged |
| `--data-raw` | Like `--data`, but `@` has no special meaning |
| `-f`, `--fail` | `--fail-on-error` |
| `-m`, `--max-time` | `--timeout`, in seconds (e.g. `2.5`) |

Put a space between a short flag and its value: `-X POST`, not `-XPOST`.

**Example output (`--format=json`):**

```json
{
  "requests": [
    {
      "response": {
        "status_code": 200,
        "time": "2025-12-02T04:39:26.450811Z",
        "duration": 176680135,
        "duration_h": "176.68ms"
      },
      "error": null,
      "error_message": null
    }
  ],
  "stats": {
    "start_time": "2025-12-02T04:39:26.450727Z",
    "end_time": "2025-12-02T04:39:26.630824Z",
    "duration": "180.09ms",
    "requests_per_second": 5.55,
    "success_count": 1,
    "error_count": 0,
    "status_codes": {
      "200": 1
    },
    "latency": {
      "min": "176.68ms",
      "avg": "176.68ms",
      "max": "176.68ms",
      "p50": "176.68ms",
      "p90": "176.68ms",
      "p99": "176.68ms"
    }
  }
}
```

---

### REST API

When the server is running, a built-in test endpoint is available that returns random HTTP responses. It is useful for verifying your setup before pointing the tool at a real API.

```bash
curl http://localhost:8080/test
```

---

## Responsible Use

> [!IMPORTANT]
> ParallelHTTP is intended **only for testing APIs, servers, and domains you own or have explicit permission to test.**
>
> Sending high-volume requests to systems without authorization may violate terms of service, computer misuse laws, or security policies. **The authors assume no liability for any misuse.**
>
> Test only what you own.

---

## Contributing

Contributions are welcome. Please open an issue to discuss significant changes before submitting a pull request.

---

## License

MIT — see [LICENSE](./LICENSE) for details.

---

<div align="center">

Built with [Go](https://go.dev/) and [Bootstrap](https://getbootstrap.com/).

If you find this useful, give it a ⭐

</div>
