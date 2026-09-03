package bidder

import (
	"context"
	"errors"
	"testing"
	"time"

	pb "ad-bidding-engine/proto/bidderpb"
)

func TestRandomStaysInRange(t *testing.T) {
	r := Random{MinCents: 50, MaxCents: 60, NoBidRate: 0.2}
	noBids := 0
	for range 2000 {
		d := r.Decide(&pb.BidRequest{})
		if d.NoBid {
			noBids++
			continue
		}
		if d.PriceCents < 50 || d.PriceCents > 60 {
			t.Fatalf("price %d out of range", d.PriceCents)
		}
	}
	if noBids == 0 {
		t.Fatal("expected some no-bids")
	}
}

func TestPacingStopsWhenBudgetIsSpentAndRefills(t *testing.T) {
	clock := time.Unix(1000, 0)
	p := NewPacing(100, 1000)
	p.now = func() time.Time { return clock }

	spent := int64(0)
	for range 100 {
		d := p.Decide(&pb.BidRequest{})
		if !d.NoBid {
			spent += d.PriceCents
		}
	}
	if spent > 1000 {
		t.Fatalf("spent %d, over the 1000 budget", spent)
	}
	if d := p.Decide(&pb.BidRequest{}); !d.NoBid {
		t.Fatalf("expected no-bid once budget is exhausted, got %+v", d)
	}

	clock = clock.Add(time.Second) // next window: budget refills
	if d := p.Decide(&pb.BidRequest{}); d.NoBid || d.PriceCents != 100 {
		t.Fatalf("expected full-price bid after refill, got %+v", d)
	}
}

func TestPacingLowersPriceAsBudgetDrains(t *testing.T) {
	p := NewPacing(100, 1000)
	first := p.Decide(&pb.BidRequest{}).PriceCents
	var last int64
	for range 5 {
		last = p.Decide(&pb.BidRequest{}).PriceCents
	}
	if last >= first {
		t.Fatalf("price should drop as budget drains: first=%d later=%d", first, last)
	}
}

func TestSlowIsSometimesTooSlow(t *testing.T) {
	s := Slow{MinCents: 1, MaxCents: 2, SlowRate: 0.5}
	slow := 0
	for range 1000 {
		if s.Decide(&pb.BidRequest{}).Delay >= 60*time.Millisecond {
			slow++
		}
	}
	if slow < 350 || slow > 650 {
		t.Fatalf("expected ~500 slow decisions out of 1000, got %d", slow)
	}
}

// The server must give up as soon as the caller's deadline passes.
func TestServerRespectsDeadline(t *testing.T) {
	s := &Server{ID: "slow", Strategy: Slow{MinCents: 1, MaxCents: 2, SlowRate: 1}} // always 60-150ms
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := s.PlaceBid(ctx, &pb.BidRequest{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	if took := time.Since(start); took > 50*time.Millisecond {
		t.Fatalf("server kept working for %v after the deadline", took)
	}
}

func TestNewRejectsUnknownStrategy(t *testing.T) {
	if _, err := New("nope", 0.3); err == nil {
		t.Fatal("expected error")
	}
	for _, name := range []string{"fixed", "random", "pacing", "slow"} {
		if _, err := New(name, 0.3); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
