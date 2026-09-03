package bidder

import (
	"context"
	"fmt"
	"time"

	pb "ad-bidding-engine/proto/bidderpb"
)

// Server is the gRPC service implementation for one bidder.
type Server struct {
	pb.UnimplementedBidderServer // forward-compatible: new RPCs return "unimplemented"

	ID       string
	Strategy Strategy
}

// PlaceBid is called by the gateway over gRPC.
func (s *Server) PlaceBid(ctx context.Context, req *pb.BidRequest) (*pb.BidResponse, error) {
	d := s.Strategy.Decide(req)

	// Simulate thinking time, but stop early if the caller gives up.
	// gRPC sends the gateway's deadline to us, so ctx is cancelled here
	// when the gateway's timeout fires: we don't waste work on a bid that
	// would be dropped anyway.
	timer := time.NewTimer(d.Delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if d.NoBid {
		return &pb.BidResponse{BidderId: s.ID, NoBid: true}, nil
	}
	return &pb.BidResponse{
		BidderId:   s.ID,
		PriceCents: d.PriceCents,
		CreativeId: fmt.Sprintf("%s-creative-%s", s.ID, req.GetCategory()),
	}, nil
}
