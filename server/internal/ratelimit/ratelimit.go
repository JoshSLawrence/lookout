// Package ratelimit implements token buckets.
//
// A Bucket is a plain value: Take works out a bucket's next state from its
// current one, so callers can keep that state wherever suits them, such as
// in Postgres. Keyed keeps one bucket per key in memory, bounded in size,
// for limits that a single process enforces on its own.
package ratelimit

import (
	"container/list"
	"sync"
	"time"
)

// Limit is a token bucket's shape: it holds at most Burst tokens and gains
// one every Every. Over a long run it allows one event every Every; after a
// quiet spell, up to Burst at once. Both must be positive.
type Limit struct {
	Every time.Duration
	Burst int
}

// PerMinute is a Limit of n events a minute, with bursts of up to burst.
func PerMinute(n, burst int) Limit {
	return Limit{Every: time.Minute / time.Duration(n), Burst: burst}
}

// refillTime is how long an empty bucket takes to fill up.
func (l Limit) refillTime() time.Duration {
	return l.Every * time.Duration(l.Burst)
}

// Bucket is a token bucket's state, held as the time it will be full
// again, so it's exact and fits in one timestamp. Until then, it lacks one
// token for every Every left. The zero Bucket is full.
type Bucket struct {
	FullAt time.Time
}

// Take takes one token from b at now, if there is one. It returns the
// bucket's next state, whether a token was taken and, if not, how long
// until one will be there. A refused Take leaves the bucket as it was.
//
// A clock that steps back makes the bucket look emptier, never fuller.
func (b Bucket) Take(l Limit, now time.Time) (next Bucket, ok bool, wait time.Duration) {
	return b.TakeN(l, 1, now)
}

// TakeN takes n tokens from b at now, all or none, as Take takes one. More
// than l.Burst can never be there at once, so n more than that are given
// once the bucket has been full for as long as the tokens over its burst
// take to come, as if it could hold them; so over any span no more go than
// the burst and that span's refill, however large n is.
func (b Bucket) TakeN(l Limit, n int, now time.Time) (next Bucket, ok bool, wait time.Duration) {
	n = max(n, 1)
	if over := n - l.Burst; over > 0 {
		if ready := b.FullAt.Add(l.Every * time.Duration(over)); now.Before(ready) {
			return b, false, ready.Sub(now)
		}
		return Bucket{FullAt: now.Add(l.Every * time.Duration(n))}, true, 0
	}
	full := b.FullAt
	if full.Before(now) {
		full = now
	}
	full = full.Add(l.Every * time.Duration(n))
	if short := full.Sub(now) - l.refillTime(); short > 0 {
		return b, false, short
	}
	return Bucket{FullAt: full}, true, 0
}

// Full reports whether b is full at now.
func (b Bucket) Full(now time.Time) bool {
	return !now.Before(b.FullAt)
}

// Keyed is a set of token buckets in memory, one per key, all with the same
// Limit. It's safe for concurrent use.
//
// It never holds more than its maximum number of keys, so a flood of
// distinct keys can't grow it without bound. A bucket that has been idle
// long enough to fill up again is dropped, since a new one would be the
// same. If it's still full after that, the least recently used bucket
// makes room.
type Keyed struct {
	limit   Limit
	maxKeys int
	now     func() time.Time

	mu    sync.Mutex
	keys  map[string]*list.Element
	order *list.List // of *entry, most recently used first
}

type entry struct {
	key    string
	bucket Bucket
}

// NewKeyed returns a Keyed of buckets shaped by l that holds at most
// maxKeys keys. now is the clock; nil means time.Now.
func NewKeyed(l Limit, maxKeys int, now func() time.Time) *Keyed {
	if now == nil {
		now = time.Now
	}
	return &Keyed{
		limit:   l,
		maxKeys: max(maxKeys, 1),
		now:     now,
		keys:    map[string]*list.Element{},
		order:   list.New(),
	}
}

// Allow takes a token from key's bucket. It reports whether there was one
// and, if not, how long until there will be.
func (k *Keyed) Allow(key string) (ok bool, wait time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	k.evictIdle(now)

	el, found := k.keys[key]
	if !found {
		for len(k.keys) >= k.maxKeys {
			k.remove(k.order.Back())
		}
		el = k.order.PushFront(&entry{key: key})
		k.keys[key] = el
	} else {
		k.order.MoveToFront(el)
	}
	e := el.Value.(*entry)
	e.bucket, ok, wait = e.bucket.Take(k.limit, now)
	return ok, wait
}

// Len is how many keys k holds.
func (k *Keyed) Len() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.keys)
}

// evictIdle drops the buckets that have been idle long enough to be full.
// The least recently used are at the back, so it stops at the first one
// that isn't full; any full ones in front of it go later.
func (k *Keyed) evictIdle(now time.Time) {
	for el := k.order.Back(); el != nil; el = k.order.Back() {
		if !el.Value.(*entry).bucket.Full(now) {
			return
		}
		k.remove(el)
	}
}

func (k *Keyed) remove(el *list.Element) {
	delete(k.keys, el.Value.(*entry).key)
	k.order.Remove(el)
}
