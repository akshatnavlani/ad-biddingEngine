// Package bidder contains the four demo bidding strategies and the gRPC
// server that wraps them. One binary runs any strategy (chosen by config),
// which is how the 4 bidder microservices are deployed.
package bidder

import (
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	pb "ad-bidding-engine/proto/bidderpb"
)

// Decision is what a strategy wants to do for one request.
type Decision struct {
	NoBid      bool
	PriceCents int64
	// Delay simulates how long the bidder "thinks" (network + model time).
	Delay time.Duration
}

// Strategy decides a bid. Implementations must be safe for concurrent use,
// because the gRPC server calls Decide from many goroutines at once.
type Strategy interface {
	Decide(req *pb.BidRequest) Decision
}

// Fixed always bids the same price, quickly. The simplest possible bidder.
type Fixed struct {
	PriceCents int64
}

func (f Fixed) Decide(req *pb.BidRequest) Decision {
	return Decision{PriceCents: f.PriceCents, Delay: jitter(1*time.Millisecond, 5*time.Millisecond)}
}

// Random bids a uniformly random price in [Min, Max], and sometimes passes.
type Random struct {
	MinCents, MaxCents int64
	NoBidRate          float64 // e.g. 0.1 = passes on 10% of requests
}

func (r Random) Decide(req *pb.BidRequest) Decision {
	d := Decision{Delay: jitter(2*time.Millisecond, 15*time.Millisecond)}
	if rand.Float64() < r.NoBidRate {
		d.NoBid = true
		return d
	}
	d.PriceCents = r.MinCents + rand.Int64N(r.MaxCents-r.MinCents+1)
	return d
}

// Pacing spreads a fixed budget evenly over time instead of spending it all
// in the first few seconds. Every second it gets BudgetPerSecond to spend.
// Each bid reserves its price from that budget; when the budget for the
// current second is used up, it stops bidding until the next second.
//
// Simplification: real bidders only pay when they win (they learn that from
// a "win notice"). We have no win notice, so we pessimistically assume every
// bid wins. See README "What I'd improve".
type Pacing struct {
	BaseCents       int64
	BudgetPerSecond int64

	mu          sync.Mutex // protects the fields below
	windowStart time.Time
	spent       int64
	now         func() time.Time // injectable clock for tests
}

func NewPacing(baseCents, budgetPerSecond int64) *Pacing {
	return &Pacing{BaseCents: baseCents, BudgetPerSecond: budgetPerSecond, now: time.Now}
}

func (p *Pacing) Decide(req *pb.BidRequest) Decision {
	d := Decision{Delay: jitter(2*time.Millisecond, 10*time.Millisecond)}

	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	if now.Sub(p.windowStart) >= time.Second {
		p.windowStart = now // new one-second window: budget refills
		p.spent = 0
	}

	// Bid less aggressively as the budget for this second runs out:
	// full price with a full budget, half price when it is nearly empty.
	remaining := p.BudgetPerSecond - p.spent
	price := p.BaseCents/2 + p.BaseCents/2*remaining/p.BudgetPerSecond
	if price <= 0 || price > remaining || price < req.GetFloorPriceCents() {
		d.NoBid = true
		return d
	}
	p.spent += price
	d.PriceCents = price
	return d
}

// Slow bids high but is often too slow. With a SlowRate of 0.3 it takes
// 60-150ms on 30% of requests, so the gateway's deadline cuts it off. This
// is the bidder that makes timeouts happen for real.
type Slow struct {
	MinCents, MaxCents int64
	SlowRate           float64
}

func (s Slow) Decide(req *pb.BidRequest) Decision {
	d := Decision{PriceCents: s.MinCents + rand.Int64N(s.MaxCents-s.MinCents+1)}
	if rand.Float64() < s.SlowRate {
		d.Delay = jitter(60*time.Millisecond, 150*time.Millisecond)
	} else {
		d.Delay = jitter(5*time.Millisecond, 30*time.Millisecond)
	}
	return d
}

// jitter returns a random duration in [min, max).
func jitter(min, max time.Duration) time.Duration {
	return min + rand.N(max-min)
}

// New builds a strategy by name. Prices are in cents.
func New(name string, slowRate float64) (Strategy, error) {
	switch name {
	case "fixed":
		return Fixed{PriceCents: 150}, nil
	case "random":
		return Random{MinCents: 50, MaxCents: 400, NoBidRate: 0.1}, nil
	case "pacing":
		return NewPacing(300, 50_000), nil // $500/second budget
	case "slow":
		return Slow{MinCents: 200, MaxCents: 500, SlowRate: slowRate}, nil
	default:
		return nil, fmt.Errorf("unknown strategy %q (want fixed, random, pacing or slow)", name)
	}
}
