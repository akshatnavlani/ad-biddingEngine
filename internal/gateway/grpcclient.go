package gateway

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "ad-bidding-engine/proto/bidderpb"
)

// grpcBidder adapts the generated gRPC client to BidderClient.
type grpcBidder struct {
	id     string
	client pb.BidderClient
}

func (g *grpcBidder) ID() string { return g.id }

func (g *grpcBidder) PlaceBid(ctx context.Context, req *pb.BidRequest) (*pb.BidResponse, error) {
	// ctx carries the deadline; gRPC sends it to the bidder in the
	// "grpc-timeout" header and fails the call locally when it passes.
	return g.client.PlaceBid(ctx, req)
}

// DialBidders parses "id=host:port,id=host:port" and opens one long-lived
// gRPC connection per bidder. Connections are reused for every request:
// HTTP/2 multiplexes many concurrent calls over one TCP connection, so we
// never pay a TCP/TLS handshake per auction.
func DialBidders(spec string) ([]BidderClient, []*grpc.ClientConn, error) {
	var clients []BidderClient
	var conns []*grpc.ClientConn
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, addr, ok := strings.Cut(part, "=")
		if !ok || id == "" || addr == "" {
			return nil, nil, fmt.Errorf("bad bidder entry %q, want id=host:port", part)
		}
		// Plaintext inside the private network; TLS would go here in production.
		conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			return nil, nil, fmt.Errorf("bidder %s: %w", id, err)
		}
		conns = append(conns, conn)
		clients = append(clients, &grpcBidder{id: id, client: pb.NewBidderClient(conn)})
	}
	if len(clients) == 0 {
		return nil, nil, fmt.Errorf("no bidders configured")
	}
	return clients, conns, nil
}
