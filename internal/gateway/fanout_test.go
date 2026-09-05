package gateway

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"testing"
	"time"

	pb "ad-bidding-engine/proto/bidderpb"
)

// fakeBidder behaves in one of four ways, with no network involved.
type fakeBidder struct {
	id       string
	behavior string // "bid", "nobid", "late", "error"
	price    int64
}

func (f fakeBidder) ID() string { return f.id }

func (f fakeBidder) PlaceBid(ctx context.Context, req *pb.BidRequest) (*pb.BidResponse, error) {
	switch f.behavior {
	case "late":
		<-ctx.Done() // never answers in time
		return nil, ctx.Err()
	case "error":
		return nil, errors.New("bidder crashed")
	case "nobid":
		return &pb.BidResponse{BidderId: f.id, NoBid: true}, nil
	default:
		return &pb.BidResponse{BidderId: f.id, PriceCents: f.price, CreativeId: f.id + "-ad"}, nil
	}
}

func TestCollectBids(t *testing.T) {
	tests := []struct {
		name         string
		bidders      []BidderClient
		wantBids     []string
		wantTimedOut []string
		wantNoBids   []string
		wantErrors   []string
	}{
		{
			name:     "all bidders answer",
			bidders:  []BidderClient{fakeBidder{"a", "bid", 100}, fakeBidder{"b", "bid", 200}},
			wantBids: []string{"a", "b"},
		},
		{
			name:         "late bidder is dropped",
			bidders:      []BidderClient{fakeBidder{"a", "bid", 100}, fakeBidder{"slow", "late", 999}},
			wantBids:     []string{"a"},
			wantTimedOut: []string{"slow"},
		},
		{
			name:         "all bidders time out",
			bidders:      []BidderClient{fakeBidder{"a", "late", 1}, fakeBidder{"b", "late", 2}},
			wantTimedOut: []string{"a", "b"},
		},
		{
			name:       "errors and no-bids are separated from bids",
			bidders:    []BidderClient{fakeBidder{"a", "error", 0}, fakeBidder{"b", "nobid", 0}, fakeBidder{"c", "bid", 5}},
			wantBids:   []string{"c"},
			wantNoBids: []string{"b"},
			wantErrors: []string{"a"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CollectBids(context.Background(), tc.bidders, &pb.BidRequest{}, 30*time.Millisecond)
			var bidIDs []string
			for _, b := range got.Bids {
				bidIDs = append(bidIDs, b.BidderID)
			}
			check(t, "bids", bidIDs, tc.wantBids)
			check(t, "timed out", got.TimedOut, tc.wantTimedOut)
			check(t, "no-bids", got.NoBids, tc.wantNoBids)
			check(t, "errors", got.Errors, tc.wantErrors)
		})
	}
}

// The deadline really bounds latency: even if every bidder hangs, we return
// right after the timeout instead of waiting for them.
func TestCollectBidsReturnsAtDeadline(t *testing.T) {
	bidders := []BidderClient{fakeBidder{"a", "late", 0}, fakeBidder{"b", "late", 0}, fakeBidder{"c", "late", 0}}
	start := time.Now()
	CollectBids(context.Background(), bidders, &pb.BidRequest{}, 40*time.Millisecond)
	took := time.Since(start)
	if took < 40*time.Millisecond || took > 200*time.Millisecond {
		t.Fatalf("took %v, expected about 40ms", took)
	}
}

// Late goroutines must not leak: after the deadline, cancel() unblocks them
// and the buffered channel lets them finish their send and exit.
func TestCollectBidsDoesNotLeakGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	bidders := []BidderClient{fakeBidder{"a", "bid", 1}, fakeBidder{"b", "late", 0}}
	for range 200 {
		CollectBids(context.Background(), bidders, &pb.BidRequest{}, time.Millisecond)
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines leaked: before=%d after=%d", before, after)
	}
}

func check(t *testing.T, what string, got, want []string) {
	t.Helper()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}
