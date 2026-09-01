package auction

import "testing"

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		bids       []Bid
		floor      int64
		wantWinner string // "" means no winner expected
		wantPrice  int64
		wantCount  int
	}{
		{
			name:       "classic second price",
			bids:       []Bid{{BidderID: "a", PriceCents: 300}, {BidderID: "b", PriceCents: 500}, {BidderID: "c", PriceCents: 200}},
			floor:      100,
			wantWinner: "b", wantPrice: 300, wantCount: 3,
		},
		{
			name:       "single bid pays the floor",
			bids:       []Bid{{BidderID: "a", PriceCents: 900}},
			floor:      150,
			wantWinner: "a", wantPrice: 150, wantCount: 1,
		},
		{
			name:      "no bids at all",
			bids:      nil,
			floor:     100,
			wantCount: 0,
		},
		{
			name:      "all bidders timed out (gateway passes an empty slice)",
			bids:      []Bid{},
			floor:     100,
			wantCount: 0,
		},
		{
			name:      "every bid below the floor",
			bids:      []Bid{{BidderID: "a", PriceCents: 50}, {BidderID: "b", PriceCents: 99}},
			floor:     100,
			wantCount: 0,
		},
		{
			name:       "bids below the floor are ignored for the second price",
			bids:       []Bid{{BidderID: "a", PriceCents: 400}, {BidderID: "b", PriceCents: 80}},
			floor:      100,
			wantWinner: "a", wantPrice: 100, wantCount: 1,
		},
		{
			name:       "bid exactly at the floor is eligible",
			bids:       []Bid{{BidderID: "a", PriceCents: 100}},
			floor:      100,
			wantWinner: "a", wantPrice: 100, wantCount: 1,
		},
		{
			name:       "tie on top price: smallest bidder ID wins and pays the tied price",
			bids:       []Bid{{BidderID: "zeta", PriceCents: 500}, {BidderID: "alpha", PriceCents: 500}, {BidderID: "mid", PriceCents: 300}},
			floor:      100,
			wantWinner: "alpha", wantPrice: 500, wantCount: 3,
		},
		{
			name:       "tie for second place does not matter for the price",
			bids:       []Bid{{BidderID: "a", PriceCents: 700}, {BidderID: "b", PriceCents: 400}, {BidderID: "c", PriceCents: 400}},
			floor:      0,
			wantWinner: "a", wantPrice: 400, wantCount: 3,
		},
		{
			name:       "zero floor with zero-price bid",
			bids:       []Bid{{BidderID: "a", PriceCents: 0}, {BidderID: "b", PriceCents: 10}},
			floor:      0,
			wantWinner: "b", wantPrice: 0, wantCount: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Run(tc.bids, tc.floor)
			if got.EligibleBids != tc.wantCount {
				t.Errorf("EligibleBids = %d, want %d", got.EligibleBids, tc.wantCount)
			}
			if tc.wantWinner == "" {
				if got.HasWinner {
					t.Fatalf("expected no winner, got %+v", got.Winner)
				}
				return
			}
			if !got.HasWinner {
				t.Fatalf("expected winner %q, got none", tc.wantWinner)
			}
			if got.Winner.BidderID != tc.wantWinner {
				t.Errorf("winner = %q, want %q", got.Winner.BidderID, tc.wantWinner)
			}
			if got.ClearingPriceCents != tc.wantPrice {
				t.Errorf("clearing price = %d, want %d", got.ClearingPriceCents, tc.wantPrice)
			}
		})
	}
}

// Run must not reorder the caller's slice (the gateway logs bids in arrival order).
func TestRunDoesNotMutateInput(t *testing.T) {
	bids := []Bid{{BidderID: "a", PriceCents: 1}, {BidderID: "b", PriceCents: 3}, {BidderID: "c", PriceCents: 2}}
	Run(bids, 0)
	if bids[0].BidderID != "a" || bids[1].BidderID != "b" || bids[2].BidderID != "c" {
		t.Fatalf("input slice was reordered: %+v", bids)
	}
}

func BenchmarkRun4Bids(b *testing.B) {
	bids := []Bid{
		{BidderID: "fixed", PriceCents: 150},
		{BidderID: "random", PriceCents: 230},
		{BidderID: "pacing", PriceCents: 180},
		{BidderID: "slow", PriceCents: 310},
	}
	for b.Loop() {
		Run(bids, 50)
	}
}
