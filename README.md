# Real-Time Ad Bidding Engine (Go)

A small ad exchange. One **gateway** receives a bid request over REST, fans
it out **in parallel over gRPC** to **4 bidder microservices**, waits at most
**80 ms** (inside a 100 ms end-to-end budget), drops late bids, and runs a
**second-price auction** on the bids that arrived in time.

```
                 POST /bid (JSON)
   client ───────────────────────────►  ┌──────────────────────────────┐
          ◄───────────────────────────  │           gateway            │
                 winner + price         │  REST API (net/http)         │
                                        │  context.WithTimeout(80ms)   │
                                        │  1 goroutine per bidder      │
                                        │  results ◄── buffered chan   │
                                        │  auction.Run (second price)  │
                                        └──┬──────┬───────┬───────┬────┘
                                 gRPC/HTTP2│      │       │       │  (deadline sent
                                           ▼      ▼       ▼       ▼   with each call)
                                        fixed  random  pacing   slow
                                        1-5ms  2-15ms  2-10ms   5-30ms (70%)
                                                                60-150ms (30%) → dropped
```

## Contents

- [Tech stack](#tech-stack)
- [Setup guide](#setup-guide)
- [Run guide](#run-guide)
- [API](#api)
- [Auction rules](#auction-rules)
- [Tests](#tests)
- [Measured performance](#measured-performance)
- [Deploying to Railway](#deploying-to-railway-not-deployed)
- [Trade-offs and what I'd improve](#trade-offs-and-what-id-improve)

## Tech stack

| Part | Tool |
|---|---|
| Language | Go (goroutines, channels, `context` deadlines) |
| Service-to-service | gRPC over HTTP/2, Protocol Buffers (`google.golang.org/grpc`, `protobuf`) |
| Public API | REST/JSON with `net/http` |
| Containers | Multi-stage Dockerfiles (distroless images), Docker Compose |
| Load testing | k6 and a custom open-loop Go load generator |
| CI | GitHub Actions (`go vet`, `go test -race`, `go build`) |
| Deploy target | Railway (config-as-code in `deploy/railway/`) |

## Layout

| Path | What it is |
|---|---|
| `proto/bidder.proto` | gRPC contract between gateway and bidders |
| `proto/bidderpb/` | Go code generated from the proto (committed) |
| `internal/auction/` | Second-price auction (pure function, no I/O) + tests |
| `internal/gateway/` | Concurrent fan-out (`fanout.go`), REST handler, gRPC client + tests |
| `internal/bidder/` | 4 bidding strategies + gRPC server + tests |
| `cmd/gateway`, `cmd/bidder` | `main` packages and one multi-stage Dockerfile each |
| `cmd/loadgen` | Load generator that reports p50/p95/p99 (no k6 needed) |
| `loadtest/bid.js` | k6 script (1,000 req/s constant arrival rate) |
| `loadtest/results/` | Raw output of the measurements quoted below |
| `deploy/railway/` | Railway config-as-code for the gateway and bidder services |

## Setup guide

### Prerequisites

- **Go**, the version in `go.mod` or newer: https://go.dev/dl/
- Optional: **Docker Desktop** for `docker compose`, **k6** for load tests,
  **protoc** only to regenerate the gRPC code, and a C compiler (gcc) for
  `go test -race`.

### Get the code

```sh
git clone https://github.com/akshatnavlani/ad-biddingEngine.git
cd ad-biddingEngine
go mod download
go build ./...
```

## Run guide

### Local processes (Windows PowerShell)

```powershell
./scripts/run-local.ps1      # builds and starts 4 bidders (:50051-50054) + gateway (:8080)
Invoke-RestMethod -Method Post http://localhost:8080/bid -Body '{"ad_slot_id":"slot-1","category":"sports"}'
./scripts/stop-local.ps1
```

### By hand (any OS)

Start each bidder in its own terminal: `BIDDER_STRATEGY=fixed PORT=50051 go run ./cmd/bidder` (repeat
for `random` 50052, `pacing` 50053, `slow` 50054), then `go run ./cmd/gateway`.

### With Docker

```sh
docker compose up --build      # 4 bidders + gateway; gateway on http://localhost:8080
```

### Try it

```sh
curl -X POST http://localhost:8080/bid -H 'Content-Type: application/json' \
     -d '{"ad_slot_id":"slot-1","category":"sports"}'
curl http://localhost:8080/healthz
```

### Load test

```sh
go run ./cmd/loadgen -rate 1000 -duration 30s -c 200
k6 run -e BASE_URL=http://localhost:8080 loadtest/bid.js
```

## API

`POST /bid`

```json
{ "ad_slot_id": "slot-1", "user_id": "u-42", "category": "sports", "floor_price_cents": 100 }
```

`ad_slot_id` is required. `request_id` and `floor_price_cents` are optional;
the default floor comes from `DEFAULT_FLOOR_CENTS`.

```json
{
  "request_id": "ebdc83fa364bad98",
  "filled": true,
  "winner": { "bidder_id": "pacing", "creative_id": "pacing-creative-sports", "bid_price_cents": 299 },
  "clearing_price_cents": 253,
  "floor_price_cents": 100,
  "bids_received": 3,
  "no_bids": [],
  "timed_out": ["slow"],
  "errors": [],
  "latency_ms": 80.137
}
```

`GET /healthz` returns `{"status":"ok","bidders":4}`.

Gateway env: `PORT` (8080), `BIDDERS` (`id=host:port,...`), `BID_TIMEOUT_MS`
(80), `DEFAULT_FLOOR_CENTS` (50). Bidder env: `BIDDER_STRATEGY`
(`fixed|random|pacing|slow`), `BIDDER_ID`, `PORT` (50051), `SLOW_RATE` (0.3).

## Auction rules

1. Bids below the floor (reserve) price are ignored.
2. Highest bid wins. On a tie, the alphabetically smallest bidder ID wins
   (deterministic).
3. The winner pays the **second-highest** eligible bid, or the **floor** if
   it was the only eligible bid. It never pays more than it bid.
4. Money is integer cents, never floats.

## Tests

```powershell
go vet ./...
go test ./...
go test -race ./...     # needs cgo + a C compiler (on Windows: $env:CGO_ENABLED=1 with gcc on PATH)
```

- `internal/auction/auction_test.go`: table-driven cases covering a normal second price,
  a single bid paying the floor, no bids, all bidders timed out, every bid below
  the floor, a bid exactly at the floor, a tie on the top price, and a tie for
  second place.
- `internal/auction/simulation_test.go`: **5,000 random auctions** compared
  with a brute-force reference written differently (nested loops, no sort).
  It also checks invariants: price ≤ winning bid and price ≥ floor.
- `internal/gateway/simulation_test.go`: **500 random rounds through the
  real HTTP handler**, with 1–6 fake bidders that randomly bid, pass, error
  or hang past the deadline. Winner and price are checked against a
  brute-force reference over only the on-time bids.
- `internal/gateway/fanout_test.go`: late bids are dropped, all-timeout,
  errors vs no-bids, returns at the deadline, no goroutine leaks.
- `internal/gateway/integration_test.go`: gateway + 4 real gRPC bidder
  servers on localhost; a hanging bidder always lands in `timed_out`.

Race detector: `go test -race -count=5 ./...` passes (verified locally with
MinGW-w64 GCC 16.2). The gateway and bidders were also built with `-race`
and put under 500 req/s for 15s (7,500 requests): no `DATA RACE` reports.

## Measured performance

Measured on a laptop (Intel i5-12500H, 16 threads, Windows 11). The load generator,
gateway and all 4 bidders ran **on the same machine** as plain processes,
and other work was running on the machine at the same time. Command:
`go run ./cmd/loadgen -rate 1000 -duration 30s -c 200`. Raw output is in
`loadtest/results/`.

| Run | Target | Achieved | Failed | p50 | p95 | p99 | max |
|---|---|---|---|---|---|---|---|
| 1000 rps, 30s (quiet machine) | 1000/s | 997/s | 0 | 23.6 ms | 80.8 ms | **81.0 ms** | 94.3 ms |
| 1000 rps, 30s | 1000/s | 998/s | 0 | 26.4 ms | 116.0 ms | 264.1 ms | 506 ms |
| 1000 rps, 30s | 1000/s | 997/s | 7 (EOF) | 31.3 ms | 286.0 ms | 594.9 ms | 947 ms |
| 1000 rps, 60s | 1000/s | 999/s | 0 | 25.0 ms | 82.1 ms | 134.0 ms | 406 ms |
| 2000 rps, 30s | 2000/s | 1995/s | 0 | 23.7 ms | 80.8 ms | **81.5 ms** | 172 ms |

The latencies are client-side, measured from each request's *scheduled*
send time (open loop).

How to read this:
- **When the machine is quiet, p99 is about 81 ms**, which is the 80 ms bidder
  deadline plus around 1 ms of overhead. The deadline sets the ceiling: about
  24% of auctions wait for the slow bidder to be cut off, so p95 and p99 sit
  right at the deadline, and p50 (~24 ms) is set by the slowest bidder that
  answers in time.
- **On a busy machine the tail is much worse** (p99 134–595 ms). Separately, I measured the OS
  timer firing 5–25 ms late in a quiet process on this laptop, and every
  service plus the load generator shares the same 16 threads. These numbers are
  not cleaned up. A fair benchmark would put the load generator on a different
  machine.
- Auction alone: `BenchmarkRun4Bids` = **216 ns/op**, 4 allocations
  (`loadtest/results/auction-bench.txt`). The auction is not the bottleneck:
  waiting for bidders is.
- **k6** (`k6 run -e BASE_URL=http://[::1]:8080 loadtest/bid.js`, 1,000 req/s
  constant arrival rate for 30s, same laptop): **997.8 req/s, 0 of 30,001 failed,
  p50 23.5 ms, p90 80.3 ms, p95 80.5 ms, p99 80.9 ms, max 101.1 ms**. Both thresholds
  (errors < 1%, p99 < 100 ms) passed. Raw output: `loadtest/results/k6-1000rps-30s.*`.
  (`[::1]` was used because another program on that machine held `127.0.0.1:8080`.)
- **k6 against the Docker Compose stack** (5 containers, Docker Desktop 29.10, same
  laptop): **997.3 req/s, 0 of 30,004 failed, p50 25.2 ms, p95 81.3 ms, p99 82.7 ms,
  max 153 ms**. Raw output: `loadtest/results/k6-docker-1000rps-30s.*`. Images:
  bidder 21.5 MB, gateway 24 MB (distroless static).
- **k6 at 2,000 req/s** (`-e RATE=2000`, 30s, local processes): **1,994.7 req/s,
  0 of 60,001 failed, p50 23.3 ms, p95 80.5 ms, p99 80.6 ms, max 89.6 ms**.
  Raw output: `loadtest/results/k6-2000rps-30s.*`.

## Deploying to Railway (not deployed)

Create one Railway project with **5 services from this repo**. For each one,
under Settings → *Config-as-code*, point it at the right file:

| Service name | Config file | Variables |
|---|---|---|
| `gateway` | `deploy/railway/gateway.json` | `BIDDERS=fixed=bidder-fixed.railway.internal:50051,random=bidder-random.railway.internal:50051,pacing=bidder-pacing.railway.internal:50051,slow=bidder-slow.railway.internal:50051`, `BID_TIMEOUT_MS=80` |
| `bidder-fixed` | `deploy/railway/bidder.json` | `BIDDER_STRATEGY=fixed`, `PORT=50051` |
| `bidder-random` | `deploy/railway/bidder.json` | `BIDDER_STRATEGY=random`, `PORT=50051` |
| `bidder-pacing` | `deploy/railway/bidder.json` | `BIDDER_STRATEGY=pacing`, `PORT=50051` |
| `bidder-slow` | `deploy/railway/bidder.json` | `BIDDER_STRATEGY=slow`, `PORT=50051` |

- Generate a public domain **only for the gateway**. Bidders stay private
  and the gateway reaches them over Railway's private network
  (`<service>.railway.internal`).
- Railway injects `PORT` for the gateway, and the gateway listens on it.
  Railway checks `/healthz` before switching traffic to a new deploy.
- The bidders listen on `:50051`, which accepts IPv6 too. Railway's private
  network is IPv6.
- Load test the deployment with `k6 run -e BASE_URL=https://<gateway-domain> loadtest/bid.js`.
  Expect higher latency than on localhost: the client is on the public internet.

## Regenerating gRPC code

The generator plugins are pinned in `go.mod` (`tool` block). With `protoc` installed:

```sh
protoc --plugin=protoc-gen-go="$(go tool -n protoc-gen-go)" \
       --plugin=protoc-gen-go-grpc="$(go tool -n protoc-gen-go-grpc)" \
       --go_out=proto/bidderpb --go_opt=paths=source_relative \
       --go-grpc_out=proto/bidderpb --go-grpc_opt=paths=source_relative \
       -I proto proto/bidder.proto
```

## Trade-offs and what I'd improve

- **No win notices.** Real exchanges tell the winner it won, and only then
  does it pay. The pacing bidder assumes every bid wins, so it under-spends.
- **Pacing spends its budget early in each second.** Probabilistic
  throttling would spread spend evenly across the second.
- **Plaintext gRPC** inside the private network. Production would use mTLS.
- **No metrics endpoint.** Next step: Prometheus histograms for latency and
  per-bidder timeout rate. Today those numbers come from the load generator.
- **Static bidder list.** Service discovery plus a circuit breaker would stop
  calling a bidder that keeps timing out.
- **Adaptive deadline.** The deadline is fixed at 80 ms. It could be lowered
  per bidder based on that bidder's own p99.
