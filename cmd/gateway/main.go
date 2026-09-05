// Command gateway runs the ad exchange: a REST API in front of the bidders.
//
// Configuration (environment variables):
//
//	PORT                 HTTP port                         (default 8080)
//	BIDDERS              id=host:port,... list of bidders  (default: the 4 local bidders)
//	BID_TIMEOUT_MS       how long to wait for bids         (default 80)
//	DEFAULT_FLOOR_CENTS  reserve price if request has none (default 50)
//
// Why 80ms? The end-to-end budget is 100ms. Waiting at most 80ms for
// bidders leaves ~20ms for JSON parsing, the auction and the network hop
// back to the caller, so responses stay under 100ms even when a bidder hangs.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"ad-bidding-engine/internal/gateway"
)

const localBidders = "fixed=localhost:50051,random=localhost:50052,pacing=localhost:50053,slow=localhost:50054"

func main() {
	port := getenv("PORT", "8080")
	timeoutMs, err := strconv.Atoi(getenv("BID_TIMEOUT_MS", "80"))
	if err != nil || timeoutMs <= 0 {
		log.Fatalf("bad BID_TIMEOUT_MS")
	}
	floor, err := strconv.ParseInt(getenv("DEFAULT_FLOOR_CENTS", "50"), 10, 64)
	if err != nil || floor < 0 {
		log.Fatalf("bad DEFAULT_FLOOR_CENTS")
	}

	bidders, conns, err := gateway.DialBidders(getenv("BIDDERS", localBidders))
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()

	srv := &gateway.Server{
		Bidders:           bidders,
		BidTimeout:        time.Duration(timeoutMs) * time.Millisecond,
		DefaultFloorCents: floor,
	}
	httpSrv := &http.Server{
		Addr:              ":" + port,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 5 * time.Second, // basic protection against slow clients
	}

	go func() {
		log.Printf("gateway listening on :%s with %d bidders, bid timeout %dms", port, len(bidders), timeoutMs)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	// Graceful shutdown: on Ctrl+C / SIGTERM stop accepting new requests and
	// give in-flight auctions up to 5s to finish.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Print("gateway shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpSrv.Shutdown(ctx)
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
