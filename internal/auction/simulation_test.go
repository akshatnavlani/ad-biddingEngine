package auction

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// referenceAuction is a deliberately naive, brute-force version of the same
// rules, written a different way (nested loops, no sorting). If Run and this
// function ever disagree, one of them has a bug.
func referenceAuction(bids []Bid, floor int64) (winner string, price int64, ok bool) {
	winnerIdx := -1
	for i, bi := range bids {
		if bi.PriceCents < floor {
			continue
		}
		beatsEveryone := true
		for j, bj := range bids {
			if i == j || bj.PriceCents < floor {
				continue
			}
			if bj.PriceCents > bi.PriceCents ||
				(bj.PriceCents == bi.PriceCents && bj.BidderID < bi.BidderID) {
				beatsEveryone = false
				break
			}
		}
		if beatsEveryone {
			winnerIdx = i
			break
		}
	}
	if winnerIdx == -1 {
		return "", 0, false
	}

	price = floor
	for j, bj := range bids {
		if j != winnerIdx && bj.PriceCents >= floor && bj.PriceCents > price {
			price = bj.PriceCents
		}
	}
	return bids[winnerIdx].BidderID, price, true
}

// TestSimulationAgainstReference runs many random auctions. Prices come from
// a tiny range (0..20) so ties and below-floor bids happen constantly.
func TestSimulationAgainstReference(t *testing.T) {
	const rounds = 5000
	rng := rand.New(rand.NewPCG(42, 2026)) // fixed seed: failures are reproducible

	ties, noFill, singles := 0, 0, 0
	for round := range rounds {
		n := rng.IntN(7) // 0..6 bids
		floor := int64(rng.IntN(11))
		bids := make([]Bid, n)
		seen := map[int64]int{}
		for i := range bids {
			p := int64(rng.IntN(21))
			seen[p]++
			bids[i] = Bid{BidderID: fmt.Sprintf("bidder-%d", rng.IntN(1000)*10+i), PriceCents: p}
		}

		got := Run(bids, floor)
		wantWinner, wantPrice, wantOK := referenceAuction(bids, floor)

		if got.HasWinner != wantOK {
			t.Fatalf("round %d: HasWinner=%v, reference=%v (bids=%+v floor=%d)", round, got.HasWinner, wantOK, bids, floor)
		}
		if !wantOK {
			noFill++
			continue
		}
		if got.Winner.BidderID != wantWinner || got.ClearingPriceCents != wantPrice {
			t.Fatalf("round %d: got (%s, %d), reference (%s, %d) bids=%+v floor=%d",
				round, got.Winner.BidderID, got.ClearingPriceCents, wantWinner, wantPrice, bids, floor)
		}
		// Invariants of a second-price auction with a reserve.
		if got.ClearingPriceCents > got.Winner.PriceCents {
			t.Fatalf("round %d: winner pays %d, more than its bid %d", round, got.ClearingPriceCents, got.Winner.PriceCents)
		}
		if got.ClearingPriceCents < floor {
			t.Fatalf("round %d: price %d below floor %d", round, got.ClearingPriceCents, floor)
		}
		if seen[got.Winner.PriceCents] > 1 {
			ties++
		}
		if got.EligibleBids == 1 {
			singles++
		}
	}
	// Make sure the random data actually exercised the interesting cases.
	if ties == 0 || noFill == 0 || singles == 0 {
		t.Fatalf("simulation did not cover edge cases: ties=%d noFill=%d singles=%d", ties, noFill, singles)
	}
	t.Logf("%d rounds verified (top-price ties=%d, no-fill=%d, single-bid=%d)", rounds, ties, noFill, singles)
}
