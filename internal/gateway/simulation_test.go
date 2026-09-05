package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestGatewaySimulation drives the real HTTP handler for 500 random rounds.
// Each round gets 1-6 fake bidders that randomly bid, pass, error out or
// hang past the deadline. Because the fakes are deterministic about being
// late, we know exactly which bids should count, and we compare the
// gateway's winner and price with a brute-force reference.
func TestGatewaySimulation(t *testing.T) {
	const rounds = 500
	rng := rand.New(rand.NewPCG(7, 99))
	behaviors := []string{"bid", "bid", "bid", "nobid", "late", "error"}

	lateRounds, filled := 0, 0
	for round := range rounds {
		n := 1 + rng.IntN(6)
		floor := int64(rng.IntN(10))
		var bidders []BidderClient
		var onTime []fakeBidder // only these bids should reach the auction
		hasLate := false
		for i := range n {
			f := fakeBidder{
				id:       fmt.Sprintf("b%d", i),
				behavior: behaviors[rng.IntN(len(behaviors))],
				price:    int64(rng.IntN(15)), // small range => lots of ties
			}
			bidders = append(bidders, f)
			if f.behavior == "bid" {
				onTime = append(onTime, f)
			}
			if f.behavior == "late" {
				hasLate = true
			}
		}
		// Only pay the deadline cost in rounds that actually have a late bidder.
		timeout := 2 * time.Second
		if hasLate {
			timeout = 15 * time.Millisecond
			lateRounds++
		}
		srv := &Server{Bidders: bidders, BidTimeout: timeout}

		body, _ := json.Marshal(map[string]any{"ad_slot_id": "slot-1", "floor_price_cents": floor})
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/bid", bytes.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("round %d: status %d: %s", round, rec.Code, rec.Body)
		}
		var resp BidResponseJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}

		wantWinner, wantPrice, wantOK := bruteForce(onTime, floor)
		if resp.Filled != wantOK {
			t.Fatalf("round %d: filled=%v want %v (bidders=%+v floor=%d)", round, resp.Filled, wantOK, bidders, floor)
		}
		if resp.BidsReceived != len(onTime) {
			t.Fatalf("round %d: bids_received=%d want %d", round, resp.BidsReceived, len(onTime))
		}
		if !wantOK {
			continue
		}
		filled++
		if resp.Winner.BidderID != wantWinner || resp.ClearingPriceCents != wantPrice {
			t.Fatalf("round %d: got (%s,%d) want (%s,%d) bidders=%+v floor=%d",
				round, resp.Winner.BidderID, resp.ClearingPriceCents, wantWinner, wantPrice, bidders, floor)
		}
	}
	t.Logf("%d rounds verified end-to-end through the handler (%d with late bidders, %d filled)", rounds, lateRounds, filled)
}

// bruteForce: the winner is the bid that no other eligible bid beats
// (higher price, or same price and smaller ID); the price is the highest
// other eligible bid, or the floor.
func bruteForce(bids []fakeBidder, floor int64) (string, int64, bool) {
	for _, w := range bids {
		if w.price < floor {
			continue
		}
		beaten := false
		for _, o := range bids {
			if o.id != w.id && o.price >= floor && (o.price > w.price || (o.price == w.price && o.id < w.id)) {
				beaten = true
			}
		}
		if beaten {
			continue
		}
		price := floor
		for _, o := range bids {
			if o.id != w.id && o.price >= floor && o.price > price {
				price = o.price
			}
		}
		return w.id, price, true
	}
	return "", 0, false
}
