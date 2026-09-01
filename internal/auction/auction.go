// Package auction implements a sealed-bid second-price (Vickrey) auction.
//
// Rules:
//  1. Bids below the floor (reserve) price are thrown away.
//  2. The highest remaining bid wins.
//  3. Ties on price are broken by the smallest BidderID (alphabetical), so
//     the same input always gives the same winner.
//  4. The winner pays the second-highest remaining bid, or the floor price
//     if it was the only eligible bid. It never pays more than it bid.
//
// All money is in integer cents: floats cannot represent 0.1 exactly, and
// money math must be exact.
package auction

import "sort"

// Bid is one bidder's answer for one impression.
type Bid struct {
	BidderID   string
	PriceCents int64
	CreativeID string
}

// Result is the outcome of one auction.
type Result struct {
	HasWinner          bool  // false = no eligible bids ("no fill")
	Winner             Bid   // valid only if HasWinner
	ClearingPriceCents int64 // what the winner actually pays
	EligibleBids       int   // bids at or above the floor
}

// Run decides the winner and the clearing price. It does not modify bids.
func Run(bids []Bid, floorCents int64) Result {
	// Keep only bids that meet the floor. Copying also means we never
	// reorder the caller's slice.
	eligible := make([]Bid, 0, len(bids))
	for _, b := range bids {
		if b.PriceCents >= floorCents {
			eligible = append(eligible, b)
		}
	}
	if len(eligible) == 0 {
		return Result{}
	}

	// Highest price first; on equal price, alphabetical bidder ID first.
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].PriceCents != eligible[j].PriceCents {
			return eligible[i].PriceCents > eligible[j].PriceCents
		}
		return eligible[i].BidderID < eligible[j].BidderID
	})

	price := floorCents // only one bid: pay the reserve
	if len(eligible) >= 2 {
		price = eligible[1].PriceCents // second price (always >= floor here)
	}
	return Result{
		HasWinner:          true,
		Winner:             eligible[0],
		ClearingPriceCents: price,
		EligibleBids:       len(eligible),
	}
}
