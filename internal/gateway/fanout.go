// Package gateway is the ad exchange: it receives a bid request over REST,
// asks every bidder in parallel over gRPC, drops late answers, and runs the
// second-price auction on whatever arrived in time.
package gateway

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"ad-bidding-engine/internal/auction"
	pb "ad-bidding-engine/proto/bidderpb"
)

// BidderClient is anything that can ask one bidder for a bid. In production
// it wraps a gRPC connection; in tests it is a fake. Keeping this an
// interface is what lets the fan-out logic be tested without a network.
type BidderClient interface {
	ID() string
	PlaceBid(ctx context.Context, req *pb.BidRequest) (*pb.BidResponse, error)
}

// Collected is everything we learned from one fan-out.
type Collected struct {
	Bids     []auction.Bid // valid bids that arrived before the deadline
	NoBids   []string      // bidders that answered "pass"
	TimedOut []string      // bidders that missed the deadline (their bids are dropped)
	Errors   []string      // bidders that failed for another reason
}

// reply is what each bidder goroutine sends back on the channel.
type reply struct {
	bidderID string
	resp     *pb.BidResponse
	err      error
}

// CollectBids sends req to every bidder at the same time and waits at most
// `timeout` for answers.
//
// How it works:
//  1. context.WithTimeout creates a deadline shared by all calls.
//  2. One goroutine per bidder makes the gRPC call and sends the result on
//     a channel.
//  3. This function reads the channel until every bidder has answered OR
//     the deadline fires, whichever is first.
//  4. Whoever has not answered by then is recorded as timed out; if a late
//     answer arrives afterwards, nobody reads it and it is dropped.
func CollectBids(parent context.Context, bidders []BidderClient, req *pb.BidRequest, timeout time.Duration) Collected {
	ctx, cancel := context.WithTimeout(parent, timeout)
	// cancel() runs when we return. That also cancels any gRPC call still in
	// flight, so slow bidders stop working on a bid we will ignore.
	defer cancel()

	// Buffered with room for every bidder: a goroutine that finishes after
	// we stopped listening can still send without blocking, so it exits
	// instead of leaking.
	replies := make(chan reply, len(bidders))

	for _, b := range bidders {
		go func(b BidderClient) {
			resp, err := b.PlaceBid(ctx, req)
			replies <- reply{bidderID: b.ID(), resp: resp, err: err}
		}(b)
	}

	var out Collected
	answered := make(map[string]bool, len(bidders))

	for len(answered) < len(bidders) {
		select {
		case r := <-replies:
			answered[r.bidderID] = true
			switch {
			case r.err != nil && isTimeout(r.err):
				out.TimedOut = append(out.TimedOut, r.bidderID)
			case r.err != nil:
				out.Errors = append(out.Errors, r.bidderID)
			case r.resp.GetNoBid():
				out.NoBids = append(out.NoBids, r.bidderID)
			default:
				out.Bids = append(out.Bids, auction.Bid{
					BidderID:   r.bidderID, // trust our own config, not the response
					PriceCents: r.resp.GetPriceCents(),
					CreativeID: r.resp.GetCreativeId(),
				})
			}
		case <-ctx.Done():
			// Deadline hit: everyone who has not answered is late.
			for _, b := range bidders {
				if !answered[b.ID()] {
					out.TimedOut = append(out.TimedOut, b.ID())
				}
			}
			return out
		}
	}
	return out
}

// isTimeout reports whether err means "ran out of time" (either the local
// context error or the gRPC status the client returns for it).
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	code := status.Code(err)
	return code == codes.DeadlineExceeded
}
