package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"ad-bidding-engine/internal/bidder"
	pb "ad-bidding-engine/proto/bidderpb"
)

// startBidder runs a real gRPC bidder server on a random local port.
func startBidder(t *testing.T, id string, s bidder.Strategy) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	pb.RegisterBidderServer(srv, &bidder.Server{ID: id, Strategy: s})
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	return fmt.Sprintf("%s=%s", id, lis.Addr())
}

// hang is a test-only strategy that never answers in time (it would take an
// hour). Using it instead of the random "slow" strategy keeps the test
// deterministic.
type hang struct{}

func (hang) Decide(*pb.BidRequest) bidder.Decision {
	return bidder.Decision{PriceCents: 999, Delay: time.Hour}
}

// TestEndToEndOverGRPC wires the gateway to 4 real gRPC bidder servers.
// The "slow" one hangs, so it must show up in timed_out on every request,
// and the other three must still produce a winner.
func TestEndToEndOverGRPC(t *testing.T) {
	addrs := []string{
		startBidder(t, "fixed", bidder.Fixed{PriceCents: 150}),
		startBidder(t, "random", bidder.Random{MinCents: 50, MaxCents: 400, NoBidRate: 0}),
		startBidder(t, "pacing", bidder.NewPacing(300, 1_000_000)),
		startBidder(t, "slow", hang{}),
	}
	clients, conns, err := DialBidders(strings.Join(addrs, ","))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	srv := httptest.NewServer((&Server{Bidders: clients, BidTimeout: 80 * time.Millisecond, DefaultFloorCents: 10}).Routes())
	defer srv.Close()

	for i := range 20 {
		resp, err := http.Post(srv.URL+"/bid", "application/json",
			bytes.NewBufferString(`{"ad_slot_id":"slot-1","category":"sports"}`))
		if err != nil {
			t.Fatal(err)
		}
		var out BidResponseJSON
		json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()

		if !out.Filled || out.Winner == nil {
			t.Fatalf("request %d: expected a winner, got %+v", i, out)
		}
		if out.Winner.BidderID == "slow" {
			t.Fatalf("request %d: slow bidder won although it is always late", i)
		}
		if len(out.TimedOut) != 1 || out.TimedOut[0] != "slow" {
			t.Fatalf("request %d: timed_out=%v, want [slow]", i, out.TimedOut)
		}
		if out.ClearingPriceCents > out.Winner.BidPriceCents {
			t.Fatalf("request %d: price %d above winning bid %d", i, out.ClearingPriceCents, out.Winner.BidPriceCents)
		}
		// The hanging bidder would take an hour; we must give up near the
		// 80ms deadline. (Loose bound: OS timer jitter on a laptop can add
		// a few tens of ms, and this test must not be flaky.)
		if out.LatencyMs > 300 {
			t.Fatalf("request %d: latency %.1fms, deadline was not enforced", i, out.LatencyMs)
		}
	}
}

func TestHealthAndValidation(t *testing.T) {
	srv := &Server{Bidders: []BidderClient{fakeBidder{"a", "bid", 1}}, BidTimeout: time.Second}
	h := srv.Routes()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status %d", rec.Code)
	}

	for _, body := range []string{`not json`, `{}`, `{"ad_slot_id":"x","floor_price_cents":-1}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/bid", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %q: status %d, want 400", body, rec.Code)
		}
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/bid", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /bid status %d, want 405", rec.Code)
	}
}
