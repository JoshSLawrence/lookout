package ratelimit_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
)

var start = time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)

// clock is a fake clock that tests move forward by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestPerMinute(t *testing.T) {
	if got, want := ratelimit.PerMinute(10, 20), (ratelimit.Limit{Every: 6 * time.Second, Burst: 20}); got != want {
		t.Errorf("PerMinute(10, 20) = %+v, want %+v", got, want)
	}
}

func TestBucketBurstThenRefill(t *testing.T) {
	l := ratelimit.PerMinute(10, 20)
	var b ratelimit.Bucket
	var ok bool
	var wait time.Duration
	for i := range 20 {
		if b, ok, _ = b.Take(l, start); !ok {
			t.Fatalf("take %d of the burst of 20 refused", i+1)
		}
	}
	if b, ok, wait = b.Take(l, start); ok || wait != 6*time.Second {
		t.Fatalf("take 21 = %v, wait %v; want refused, wait 6s", ok, wait)
	}

	// Partway to the next token, the wait shrinks.
	if b, ok, wait = b.Take(l, start.Add(4*time.Second)); ok || wait != 2*time.Second {
		t.Fatalf("take after 4s = %v, wait %v; want refused, wait 2s", ok, wait)
	}
	if b, ok, _ = b.Take(l, start.Add(6*time.Second)); !ok {
		t.Fatal("take after 6s refused, want the refilled token")
	}
	if _, ok, _ = b.Take(l, start.Add(6*time.Second)); ok {
		t.Fatal("a second take after 6s succeeded, want only one token refilled")
	}

	// After long enough, it's full again, and no fuller.
	later := start.Add(time.Hour)
	for i := range 20 {
		if b, ok, _ = b.Take(l, later); !ok {
			t.Fatalf("take %d after an hour refused, want a full bucket", i+1)
		}
	}
	if _, ok, _ = b.Take(l, later); ok {
		t.Fatal("take 21 after an hour succeeded, want the bucket capped at its burst")
	}
}

func TestBucketClockStepsBack(t *testing.T) {
	l := ratelimit.PerMinute(10, 1)
	b, ok, _ := ratelimit.Bucket{}.Take(l, start)
	if !ok {
		t.Fatal("first take refused")
	}
	if _, ok, _ := b.Take(l, start.Add(-time.Hour)); ok {
		t.Error("take with the clock an hour back succeeded, want refused: a clock stepping back mustn't refill the bucket")
	}
}

// TakeN takes all it asks for or none, waits for as many as it lacks, and
// takes no more than a full bucket holds.
func TestBucketTakeN(t *testing.T) {
	l := ratelimit.PerMinute(300, 300)
	b, ok, _ := ratelimit.Bucket{}.TakeN(l, 298, start)
	if !ok {
		t.Fatal("taking 298 of a full 300 refused")
	}
	if _, ok, wait := b.TakeN(l, 5, start); ok || wait != 3*l.Every {
		t.Fatalf("taking 5 with 2 left = %v, wait %v; want refused, wait for 3", ok, wait)
	}
	if b, ok, _ = b.TakeN(l, 2, start); !ok {
		t.Fatal("taking the last 2 refused")
	}
	if _, ok, _ := b.TakeN(l, 1, start); ok {
		t.Fatal("taking from an empty bucket succeeded")
	}
	// More than a bucket holds comes from a full one as a debt, which its
	// refill pays back before anything more is taken.
	b, ok, _ = ratelimit.Bucket{}.TakeN(l, 450, start)
	if !ok {
		t.Fatal("taking more than the burst from a full bucket refused, want it taken as a debt")
	}
	// The 150 over the burst take 30 seconds to pay back, then the next
	// token a fifth of a second more.
	if _, ok, wait := b.Take(l, start.Add(29*time.Second)); ok || wait != time.Second+l.Every {
		t.Errorf("a take while in debt = %v, wait %v; want refused for %v", ok, wait, time.Second+l.Every)
	}
	if _, ok, _ := b.Take(l, start.Add(30*time.Second+l.Every)); !ok {
		t.Error("a take once the debt is paid back refused")
	}
	// More than a bucket holds waits until it's full.
	part, _, _ := ratelimit.Bucket{}.TakeN(l, 1, start)
	if _, ok, wait := part.TakeN(l, 450, start); ok || wait != l.Every {
		t.Errorf("taking more than the burst from a bucket a token short = %v, wait %v; want refused until it's full", ok, wait)
	}
}

func TestKeyedSeparatesKeys(t *testing.T) {
	c := &clock{t: start}
	k := ratelimit.NewKeyed(ratelimit.PerMinute(10, 2), 100, c.now)
	for range 2 {
		if ok, _ := k.Allow("a"); !ok {
			t.Fatal("a's burst refused")
		}
	}
	if ok, wait := k.Allow("a"); ok || wait != 6*time.Second {
		t.Fatalf("a's third = %v, wait %v; want refused, wait 6s", ok, wait)
	}
	if ok, _ := k.Allow("b"); !ok {
		t.Fatal("b refused because a spent its bucket")
	}
	c.advance(6 * time.Second)
	if ok, _ := k.Allow("a"); !ok {
		t.Fatal("a refused after its bucket refilled a token")
	}
}

func TestKeyedEvictsIdleBuckets(t *testing.T) {
	c := &clock{t: start}
	// Each bucket spends its burst, so refills in 2 × 6s = 12s.
	k := ratelimit.NewKeyed(ratelimit.PerMinute(10, 2), 100, c.now)
	spend := func(key string) {
		k.Allow(key)
		k.Allow(key)
	}
	for i := range 50 {
		spend(fmt.Sprint("idle-", i))
	}
	c.advance(6 * time.Second)
	spend("recent")
	if n := k.Len(); n != 51 {
		t.Fatalf("Len = %d before any bucket is full again, want 51", n)
	}

	c.advance(6 * time.Second)
	k.Allow("new")
	if n := k.Len(); n != 2 {
		t.Errorf("Len = %d after 12s, want 2: the 50 refilled buckets dropped, recent and new kept", n)
	}
}

func TestKeyedEvictionLosesNothing(t *testing.T) {
	c := &clock{t: start}
	k := ratelimit.NewKeyed(ratelimit.PerMinute(10, 2), 100, c.now)
	k.Allow("a")
	k.Allow("a")
	// a's bucket refills to 2 over 12s, then is dropped; a new one is the
	// same.
	c.advance(12 * time.Second)
	k.Allow("b")
	for range 2 {
		if ok, _ := k.Allow("a"); !ok {
			t.Fatal("a refused after its idle bucket was dropped, want a full new one")
		}
	}
	if ok, _ := k.Allow("a"); ok {
		t.Fatal("a allowed past its burst")
	}
}

func TestKeyedCapsKeys(t *testing.T) {
	c := &clock{t: start}
	k := ratelimit.NewKeyed(ratelimit.PerMinute(10, 1), 3, c.now)
	k.Allow("a")
	k.Allow("b")
	k.Allow("c")
	// a is used again, so b is now the least recently used.
	k.Allow("a")
	k.Allow("d")
	if n := k.Len(); n != 3 {
		t.Fatalf("Len = %d, want the cap of 3", n)
	}
	// a and c kept their spent buckets; b's was dropped, so it starts full.
	for _, key := range []string{"a", "c"} {
		if ok, _ := k.Allow(key); ok {
			t.Errorf("%s allowed, want its spent bucket kept", key)
		}
	}
	if ok, _ := k.Allow("b"); !ok {
		t.Error("b refused, want its bucket dropped as the least recently used")
	}

	for i := range 1000 {
		k.Allow(fmt.Sprint("flood-", i))
	}
	if n := k.Len(); n != 3 {
		t.Errorf("Len = %d after a flood of keys, want the cap of 3", n)
	}
}

func TestKeyedConcurrent(t *testing.T) {
	k := ratelimit.NewKeyed(ratelimit.PerMinute(1, 100), 10, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 8 {
		wg.Go(func() {
			for range 50 {
				if ok, _ := k.Allow("shared"); ok {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if allowed != 100 {
		t.Errorf("%d of 400 concurrent takes allowed, want exactly the burst of 100", allowed)
	}
}
