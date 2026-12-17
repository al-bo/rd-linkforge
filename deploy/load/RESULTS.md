# Redirect load test · 17 December 2026

**The latency target was met in one of three runs.** All runs sustained more than 5,000 valid redirects per second. All 910,922 requests returned HTTP 302 with the expected destination, and MongoDB stored 910,922 clicks.

## Measured windows

| Run | Valid redirects | Valid RPS | p50 ms | p95 ms | p99 ms | Max ms | Skipped by k6 | Saved clicks |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 301,650 | 5,027.15 | 0.195 | 0.998 | 13.129 | 883.48 | 4,352 | 301,650 |
| 2 | 303,271 | 5,054.30 | 0.203 | 1.096 | 16.657 | 679.69 | 2,734 | 303,271 |
| 3 | 306,001 | 5,099.93 | 0.193 | 0.616 | 4.573 | 142.76 | 0 | 306,001 |

The aggregate rate was 5,060.46 valid redirects/s over 180.008 seconds. Percentiles are reported per run. The [raw results](results-2026-12-17.json) include a separate 10-second warm-up and a 16-second profiling run. Neither contributes to the table.

## Reproduction

Run [`make load-test`](../../README.md#redirect-load-test) from the repository root. The command exits with a nonzero status if any measured window fails. The recorded run exited with status 1.

- Service revision `3c9ae12` on Apple M2, 16 GiB RAM. Docker Desktop used Linux arm64, 8 virtual CPUs and 7.65 GiB RAM. The load generator, one Linkforge instance, PostgreSQL 16, MongoDB 7 and Prometheus ran on the same Docker host.
- Grafana k6 1.3.0 scheduled 5,100 iterations/s with 768 preallocated virtual users. Each iteration sent one HTTP GET through the Docker network. It validated the response status and location without following the redirect. Logging was set to `warn`.
- The service resolved 256 codes in rotation. Warm-up incurred 256 cache misses. All measured lookups hit the cache. This tests warm redirects with click recording enabled. Cold-cache traffic and Internet latency are outside the measurement.

## Reading the counters

- k6 reported 7,086 skipped iterations across the first two runs. Those scheduled requests never started. All issued requests succeeded. The worker queue drained after every window, and `clicks_dropped_total` remained zero. The runner's `consistent` check also requires zero skipped iterations.
- At the client, 14,008 requests (1.54%) exceeded 5 ms. The server histogram recorded 101 handlers above 5 ms. The Go middleware measures handler execution, excluding time before the handler starts and final response flushing. The client also observes connection and network delays. The measurements alone cannot attribute the gap to a specific component.
- The separate 10-second CPU capture contained 4.45 CPU-seconds. The largest flat sample was `internal/runtime/syscall.Syscall6` at 26.97%. Cumulative samples included HTTP response finalization at 22.47%, click workers at 10.56% and the sharded cache lookup at 0.90%. CPU samples do not measure time spent waiting.

## Control request

On a fresh stack, the same generator requested `GET /healthz` and checked for HTTP 200. After a 10-second warm-up, the 60-second control returned 303,351 successful responses, with 2,652 skipped iterations. Client p50 was 0.181 ms, p95 was 0.555 ms and p99 was 17.805 ms. The client recorded 4,944 requests over 5 ms, compared with 21 in the server histogram.

The delay also occurred on a route that skips link resolution, database access and click submission. To isolate the cause, the next experiment should place the generator on a separate host and record client scheduling and response latency over the same intervals.
