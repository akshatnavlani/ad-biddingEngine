package gateway

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"ad-bidding-engine/internal/auction"
	pb "ad-bidding-engine/proto/bidderpb"
)

// BidRequestJSON is the public REST request body for POST /bid.
type BidRequestJSON struct {
	RequestID       string `json:"request_id"` // optional; generated if empty
	AdSlotID        string `json:"ad_slot_id"`
	UserID          string `json:"user_id"`
	Category        string `json:"category"`
	FloorPriceCents *int64 `json:"floor_price_cents"` // optional; pointer so 0 is a valid floor
}

// WinnerJSON describes the winning bid.
type WinnerJSON struct {
	BidderID      string `json:"bidder_id"`
	CreativeID    string `json:"creative_id"`
	BidPriceCents int64  `json:"bid_price_cents"`
}

// BidResponseJSON is the public REST response.
type BidResponseJSON struct {
	RequestID          string      `json:"request_id"`
	Filled             bool        `json:"filled"` // false = nobody won ("no fill")
	Winner             *WinnerJSON `json:"winner"`
	ClearingPriceCents int64       `json:"clearing_price_cents"`
	FloorPriceCents    int64       `json:"floor_price_cents"`
	BidsReceived       int         `json:"bids_received"`
	NoBids             []string    `json:"no_bids"`
	TimedOut           []string    `json:"timed_out"`
	Errors             []string    `json:"errors"`
	LatencyMs          float64     `json:"latency_ms"`
}

// Server holds the gateway's configuration and bidder connections.
type Server struct {
	Bidders           []BidderClient
	BidTimeout        time.Duration // how long we wait for bidders
	DefaultFloorCents int64
}

// Routes returns the HTTP handler with all endpoints registered.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /bid", s.handleBid)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "bidders": len(s.Bidders)})
}

func (s *Server) handleBid(w http.ResponseWriter, r *http.Request) {
	start := time.Now()

	var in BidRequestJSON
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // refuse bodies over 1 MiB
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	if in.AdSlotID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ad_slot_id is required"})
		return
	}
	floor := s.DefaultFloorCents
	if in.FloorPriceCents != nil {
		floor = *in.FloorPriceCents
	}
	if floor < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "floor_price_cents must be >= 0"})
		return
	}
	if in.RequestID == "" {
		in.RequestID = newID()
	}

	req := &pb.BidRequest{
		RequestId:       in.RequestID,
		AdSlotId:        in.AdSlotID,
		UserId:          in.UserID,
		Category:        in.Category,
		FloorPriceCents: floor,
	}

	// 1. Fan out to all bidders under the deadline.
	// r.Context() is cancelled if the HTTP client disconnects, which then
	// also cancels the bidder calls.
	got := CollectBids(r.Context(), s.Bidders, req, s.BidTimeout)

	// 2. Run the auction on the bids that arrived in time.
	res := auction.Run(got.Bids, floor)

	out := BidResponseJSON{
		RequestID:       in.RequestID,
		Filled:          res.HasWinner,
		FloorPriceCents: floor,
		BidsReceived:    len(got.Bids),
		NoBids:          nonNil(got.NoBids),
		TimedOut:        nonNil(got.TimedOut),
		Errors:          nonNil(got.Errors),
	}
	if res.HasWinner {
		out.Winner = &WinnerJSON{
			BidderID:      res.Winner.BidderID,
			CreativeID:    res.Winner.CreativeID,
			BidPriceCents: res.Winner.PriceCents,
		}
		out.ClearingPriceCents = res.ClearingPriceCents
	}
	out.LatencyMs = float64(time.Since(start).Microseconds()) / 1000
	writeJSON(w, http.StatusOK, out)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// nonNil makes empty lists encode as [] instead of null in JSON.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
