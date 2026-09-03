// Command bidder runs one bidder microservice (a gRPC server).
//
// Configuration (environment variables):
//
//	BIDDER_STRATEGY  fixed | random | pacing | slow   (required)
//	BIDDER_ID        name reported in responses       (default: the strategy)
//	PORT             gRPC listen port                 (default: 50051)
//	SLOW_RATE        fraction of slow replies, "slow" strategy only (default 0.3)
package main

import (
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"ad-bidding-engine/internal/bidder"
	pb "ad-bidding-engine/proto/bidderpb"
)

func main() {
	name := os.Getenv("BIDDER_STRATEGY")
	id := getenv("BIDDER_ID", name)
	port := getenv("PORT", "50051")
	slowRate, err := strconv.ParseFloat(getenv("SLOW_RATE", "0.3"), 64)
	if err != nil {
		log.Fatalf("bad SLOW_RATE: %v", err)
	}

	strategy, err := bidder.New(name, slowRate)
	if err != nil {
		log.Fatal(err)
	}

	lis, err := net.Listen("tcp", ":"+port) // ":port" listens on IPv4 and IPv6
	if err != nil {
		log.Fatalf("listen: %v", err)
	}

	srv := grpc.NewServer()
	pb.RegisterBidderServer(srv, &bidder.Server{ID: id, Strategy: strategy})
	healthpb.RegisterHealthServer(srv, health.NewServer()) // standard gRPC health check

	// Stop cleanly on Ctrl+C / docker stop: finish in-flight RPCs first.
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		log.Printf("bidder %s shutting down", id)
		srv.GracefulStop()
	}()

	log.Printf("bidder %s (strategy=%s) listening on :%s", id, name, port)
	if err := srv.Serve(lis); err != nil {
		log.Fatalf("serve: %v", err)
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
