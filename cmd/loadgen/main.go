// Command loadgen is a small load generator and latency reporter, so the
// gateway can be measured without k6.
//
//	go run ./cmd/loadgen -url http://localhost:8080 -rate 1000 -duration 30s
//
// It is "open loop": requests are scheduled at a fixed rate whether or not
// earlier ones have finished, and latency is measured from the *scheduled*
// send time. A closed-loop tool (send, wait, send) quietly sends less when
// the server slows down and hides the delay ("coordinated omission").
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type result struct {
	latency   time.Duration // client-observed, from scheduled send time
	serverMs  float64       // latency_ms reported by the gateway itself
	status    int           // 0 = transport error
	errText   string        // transport error message, if any
	filled    bool
	timedOut  []string
	bidsCount int
}

func main() {
	url := flag.String("url", "http://localhost:8080", "gateway base URL")
	rate := flag.Int("rate", 1000, "requests per second to send")
	duration := flag.Duration("duration", 30*time.Second, "how long to send for")
	workers := flag.Int("c", 200, "max concurrent in-flight requests")
	flag.Parse()

	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        *workers,
			MaxIdleConnsPerHost: *workers, // reuse keep-alive connections
		},
	}

	// Scheduler: put one "scheduled send time" on the channel per request.
	jobs := make(chan time.Time, *rate*int(duration.Seconds()+1))
	interval := time.Second / time.Duration(*rate)
	start := time.Now()
	go func() {
		for i := 0; ; i++ {
			at := start.Add(time.Duration(i) * interval)
			if at.Sub(start) >= *duration {
				break
			}
			time.Sleep(time.Until(at))
			jobs <- at
		}
		close(jobs)
	}()

	results := make(chan result, cap(jobs))
	var wg sync.WaitGroup
	for range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for at := range jobs {
				results <- send(client, *url, at)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	close(results)

	report(results, elapsed, *rate, *duration)
}

func send(client *http.Client, url string, scheduled time.Time) result {
	body := []byte(`{"ad_slot_id":"slot-123","user_id":"u-42","category":"sports"}`)
	resp, err := client.Post(url+"/bid", "application/json", bytes.NewReader(body))
	if err != nil {
		return result{latency: time.Since(scheduled), errText: err.Error()}
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r := result{latency: time.Since(scheduled), status: resp.StatusCode}

	var out struct {
		Filled       bool     `json:"filled"`
		TimedOut     []string `json:"timed_out"`
		BidsReceived int      `json:"bids_received"`
		LatencyMs    float64  `json:"latency_ms"`
	}
	if json.Unmarshal(data, &out) == nil {
		r.filled, r.timedOut, r.bidsCount, r.serverMs = out.Filled, out.TimedOut, out.BidsReceived, out.LatencyMs
	}
	return r
}

func report(results chan result, elapsed time.Duration, rate int, duration time.Duration) {
	var lat []time.Duration
	var srv []float64
	ok, failed, filled, anyTimeout, bids := 0, 0, 0, 0, 0
	timeoutsBy := map[string]int{}
	errorKinds := map[string]int{}
	for r := range results {
		if r.status != http.StatusOK {
			failed++
			kind := fmt.Sprintf("HTTP %d", r.status)
			if r.status == 0 {
				kind = r.errText
				if i := strings.LastIndex(kind, ": "); i >= 0 {
					kind = kind[i+2:] // keep the root cause, drop the URL
				}
			}
			errorKinds[kind]++
			continue
		}
		ok++
		lat = append(lat, r.latency)
		srv = append(srv, r.serverMs)
		bids += r.bidsCount
		if r.filled {
			filled++
		}
		if len(r.timedOut) > 0 {
			anyTimeout++
		}
		for _, id := range r.timedOut {
			timeoutsBy[id]++
		}
	}
	if ok == 0 {
		fmt.Fprintf(os.Stderr, "no successful requests (%d failed) - is the gateway running?\n", failed)
		os.Exit(1)
	}
	slices.Sort(lat)
	slices.Sort(srv)
	pct := func(p float64) time.Duration { return lat[min(len(lat)-1, int(p*float64(len(lat))))] }
	spct := func(p float64) float64 { return srv[min(len(srv)-1, int(p*float64(len(srv))))] }

	fmt.Printf("target:      %d req/s for %v\n", rate, duration)
	fmt.Printf("completed:   %d ok, %d failed in %v\n", ok, failed, elapsed.Round(time.Millisecond))
	fmt.Printf("throughput:  %.0f req/s\n", float64(ok)/elapsed.Seconds())
	for kind, n := range errorKinds {
		fmt.Printf("  failure: %d x %s\n", n, kind)
	}
	fmt.Printf("client latency (incl. queueing): p50=%v p95=%v p99=%v max=%v\n",
		ms(pct(0.50)), ms(pct(0.95)), ms(pct(0.99)), ms(lat[len(lat)-1]))
	fmt.Printf("gateway-reported latency:        p50=%.1fms p95=%.1fms p99=%.1fms max=%.1fms\n",
		spct(0.50), spct(0.95), spct(0.99), srv[len(srv)-1])
	fmt.Printf("fill rate:   %.1f%%   avg bids/auction: %.2f\n", 100*float64(filled)/float64(ok), float64(bids)/float64(ok))
	fmt.Printf("auctions with >=1 timed-out bidder: %.1f%%\n", 100*float64(anyTimeout)/float64(ok))
	for id, n := range timeoutsBy {
		fmt.Printf("  %-8s timed out on %.1f%% of auctions\n", id, 100*float64(n)/float64(ok))
	}
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000) }
