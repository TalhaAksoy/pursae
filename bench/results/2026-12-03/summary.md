# Benchmark results 2026-12-03

Host: Apple M2 Pro, 32 GB; Docker 29.7.2 with 12 CPUs / 7.7 GB. Load: k6 (grafana/k6:1.3.0), 10 virtual users, 20s per run after a 5s warm-up, median of 3 runs. Limits per stack: app 2 CPU / 1 GiB, database 1 CPU / 1 GiB (WordPress also gets nginx 1 CPU / 256 MiB and, tuned, Redis 0.5 CPU / 256 MiB). PHP runs with OPcache + JIT (tracing).

## Throughput (req/s, higher is better)

| Endpoint | WP stock | Pursae, no cache | Pursae, cache |
|---|---:|---:|---:|
| Home | 48 | 487 | 36,415 |
| Single post | 55 | 629 | 32,696 |
| Search | 48 | 22 | 32,725 |
| REST posts list | 76 | 938 | 1,240 |
| Admin post list (logged in) | 50 | 263 | 257 |
| Block editor (logged in) | 22 | 149 | 161 |

## TTFB p50 under load (ms)

| Endpoint | WP stock | Pursae, no cache | Pursae, cache |
|---|---:|---:|---:|
| Home | 199.0 | 19.5 | 0.2 |
| Single post | 185.8 | 9.0 | 0.2 |
| Search | 202.7 | 481.8 | 0.2 |
| REST posts list | 119.0 | 8.3 | 7.3 |
| Admin post list (logged in) | 166.3 | 24.6 | 25.6 |
| Block editor (logged in) | 402.3 | 66.6 | 57.1 |

## Latency p95 under load (ms)

| Endpoint | WP stock | Pursae, no cache | Pursae, cache |
|---|---:|---:|---:|
| Home | 282.2 | 30.1 | 0.6 |
| Single post | 257.3 | 54.7 | 0.6 |
| Search | 270.5 | 599.6 | 0.7 |
| REST posts list | 180.4 | 27.6 | 13.7 |
| Admin post list (logged in) | 267.3 | 74.0 | 75.2 |
| Block editor (logged in) | 575.1 | 96.5 | 94.8 |

## Latency p99 under load (ms)

| Endpoint | WP stock | Pursae, no cache | Pursae, cache |
|---|---:|---:|---:|
| Home | 303.1 | 45.7 | 1.1 |
| Single post | 292.9 | 62.7 | 1.2 |
| Search | 317.2 | 691.7 | 1.1 |
| REST posts list | 201.1 | 39.6 | 18.9 |
| Admin post list (logged in) | 294.7 | 82.6 | 81.9 |
| Block editor (logged in) | 682.7 | 128.2 | 141.4 |

## First request after a restart (cold): single-request TTFB · DB queries

| Endpoint | WP stock | Pursae, no cache | Pursae, cache |
|---|---:|---:|---:|

## Second request (warm): single-request TTFB · DB queries

| Endpoint | WP stock | Pursae, no cache | Pursae, cache |
|---|---:|---:|---:|

## Resources

| Metric | WP stock | Pursae, no cache | Pursae, cache |
|---|---:|---:|---:|
| Memory idle (MiB, all containers) | — | — | — |
| Memory peak under load (MiB) | — | — | — |
| Cold start, whole stack (s) | — | — | — |
| Cold start, app only (s) | — | — | — |
| Docker images (MB) | — | — | — |
| Install on disk (MB, no uploads) | — | — | — |
| Database size (MB) | — | — | — |
| Database tables | — | — | — |

