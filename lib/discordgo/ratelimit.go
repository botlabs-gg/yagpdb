package discordgo

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// customRateLimit holds information for defining a custom rate limit
type customRateLimit struct {
	suffix   string
	requests int
	reset    time.Duration
}

// RateLimiter holds all ratelimit buckets
type RateLimiter struct {
	sync.Mutex
	global           *int64
	buckets          map[string]*Bucket
	customRateLimits []*customRateLimit

	MaxConcurrentRequests int
	numConcurrentLocks    *int32

	lastSweep time.Time
}

// Buckets are made per interaction and per webhook token, so idle ones are removed to keep the map from growing forever.
const (
	bucketSweepInterval = time.Minute
	bucketIdleTTL       = 10 * time.Minute
)

// NewRatelimiter returns a new RateLimiter
func NewRatelimiter() *RateLimiter {

	return &RateLimiter{
		buckets:            make(map[string]*Bucket),
		global:             new(int64),
		numConcurrentLocks: new(int32),

		// with higher precision ratelimit headers enabled, this is no longer needed
		// customRateLimits: []*customRateLimit{
		// 	&customRateLimit{
		// 		suffix:   "/reactions//",
		// 		requests: 1,
		// 		reset:    250 * time.Millisecond,
		// 	},
		// },
	}
}

// sweepIdleBuckets must be called with the ratelimiter locked.
func (r *RateLimiter) sweepIdleBuckets(now time.Time) {
	r.lastSweep = now
	for key, b := range r.buckets {
		if now.Sub(time.Unix(0, atomic.LoadInt64(&b.lastUsed))) < bucketIdleTTL || !b.TryLock() {
			continue
		}
		if !b.reset.After(now) {
			delete(r.buckets, key)
		}
		b.Unlock()
	}
}

func (r *RateLimiter) CurrentConcurrentLocks() int {
	return int(atomic.LoadInt32(r.numConcurrentLocks))
}

// GetBucket retrieves or creates a bucket
func (r *RateLimiter) GetBucket(key string) *Bucket {
	return r.getBucket(key, time.Time{})
}

// GetBucketWithDeadline retrieves or creates a bucket whose requests are dropped with ErrInteractionExpired once
// the deadline has passed, including requests that were already waiting on the bucket.
func (r *RateLimiter) GetBucketWithDeadline(key string, deadline time.Time) *Bucket {
	return r.getBucket(key, deadline)
}

func (r *RateLimiter) getBucket(key string, deadline time.Time) *Bucket {
	r.Lock()
	defer r.Unlock()

	now := time.Now()
	if now.Sub(r.lastSweep) >= bucketSweepInterval {
		r.sweepIdleBuckets(now)
	}

	if bucket, ok := r.buckets[key]; ok {
		atomic.StoreInt64(&bucket.lastUsed, now.UnixNano())
		return bucket
	}

	b := &Bucket{
		Remaining:   1,
		Key:         key,
		global:      r.global,
		lockCounter: new(int64),
		deadline:    deadline,
		lastUsed:    now.UnixNano(),
	}

	if r.MaxConcurrentRequests > 0 {
		b.numConcurrentLocks = r.numConcurrentLocks
	}

	// Check if there is a custom ratelimit set for this bucket ID.
	for _, rl := range r.customRateLimits {
		if strings.HasSuffix(b.Key, rl.suffix) {
			b.customRateLimit = rl
			break
		}
	}

	r.buckets[key] = b
	return b
}

// GetWaitTime returns the duration you should wait for a Bucket
func (r *RateLimiter) GetWaitTime(b *Bucket, minRemaining int) time.Duration {
	// If we ran out of calls and the reset time is still ahead of us
	// then we need to take it easy and relax a little

	wait := time.Duration(0)
	if b.Remaining < minRemaining && b.reset.After(time.Now()) {
		wait = time.Until(b.reset)
	}

	// Check for global ratelimits
	sleepTo := time.Unix(0, atomic.LoadInt64(r.global))
	if now := time.Now(); now.Before(sleepTo) {

		// time until the global ratelimit is over
		globalWait := sleepTo.Sub(now)

		if globalWait < wait {
			// if the per route wait time is greater than the global wait time
			// return the per route wait time
			return wait
		}

		// otherwise return the global wait
		return globalWait
	}

	// either 0 or the per route wait time
	return wait
}

// LockBucket Locks until a request can be made
func (r *RateLimiter) LockBucket(bucketID string) (b *Bucket, lockID int64) {
	bucket := r.GetBucket(bucketID)
	id := r.LockBucketObject(bucket)
	return bucket, id
}

// LockBucketObject Locks an already resolved bucket until a request can be made
func (r *RateLimiter) LockBucketObject(b *Bucket) (lockID int64) {
	b.Lock()

	r.waitUntilAllowed(b)

	didWaitForMaxCCR := false
	if r.MaxConcurrentRequests > 0 {
		// sleep until were below the maximum
		for {
			numNow := atomic.AddInt32(r.numConcurrentLocks, 1)
			if int(numNow) > r.MaxConcurrentRequests {
				atomic.AddInt32(r.numConcurrentLocks, -1)
				didWaitForMaxCCR = true
				time.Sleep(time.Millisecond * 25)
			} else {
				break
			}
		}
	}

	if didWaitForMaxCCR {
		// If things changed while waiting for max ccr (like a global ratelimit)
		r.waitUntilAllowed(b)
	}

	b.Remaining--

	counter := atomic.AddInt64(b.lockCounter, 1)
	return counter
}

// waitUntilAllowed sleeps in short steps so a global pause that is lifted early also ends the wait early.
func (r *RateLimiter) waitUntilAllowed(b *Bucket) {
	for {
		wait := r.GetWaitTime(b, 1)
		if wait <= 0 {
			return
		}
		time.Sleep(min(wait, time.Second))
	}
}

func (r *RateLimiter) SetGlobalTriggered(to time.Time) {
	atomic.StoreInt64(r.global, to.UnixNano())
}

// GlobalTriggeredUntil returns when the current global pause ends, which is in the past when there is none.
func (r *RateLimiter) GlobalTriggeredUntil() time.Time {
	return time.Unix(0, atomic.LoadInt64(r.global))
}

// ClearGlobalTriggered lifts the global pause, unless it was extended past until in the meantime.
func (r *RateLimiter) ClearGlobalTriggered(until time.Time) bool {
	current := atomic.LoadInt64(r.global)
	if current > until.UnixNano() {
		return false
	}
	return atomic.CompareAndSwapInt64(r.global, current, 0)
}

// Bucket represents a ratelimit bucket, each bucket gets ratelimited individually (-global ratelimits)
type Bucket struct {
	sync.Mutex
	Key                string
	Remaining          int
	reset              time.Time
	global             *int64
	numConcurrentLocks *int32

	lastReset       time.Time
	customRateLimit *customRateLimit
	Userdata        any

	lockCounter *int64

	deadline time.Time
	lastUsed int64
}

// Expired reports whether requests on this bucket are past their deadline and can only fail.
func (b *Bucket) Expired() bool {
	return !b.deadline.IsZero() && time.Now().After(b.deadline)
}

// Release unlocks the bucket and reads the headers to update the buckets ratelimit info
// and locks up the whole thing in case if there's a global ratelimit.
func (b *Bucket) Release(headers http.Header, lockCounter int64) error {
	if atomic.LoadInt64(b.lockCounter) != lockCounter {
		// attempted double unlock
		return nil
	}

	defer b.Unlock()

	// make sure that we can no longer unlock with the same ID
	atomic.AddInt64(b.lockCounter, 1)

	if b.numConcurrentLocks != nil {
		atomic.AddInt32(b.numConcurrentLocks, -1)
	}

	// Check if the bucket uses a custom ratelimiter
	if rl := b.customRateLimit; rl != nil {
		if time.Since(b.lastReset) >= rl.reset {
			b.Remaining = rl.requests - 1
			b.lastReset = time.Now()
		}
		if b.Remaining < 1 {
			b.reset = time.Now().Add(rl.reset)
		}
		return nil
	}

	if headers == nil {
		return nil
	}

	// X-RateLimit-Reset is a fixed point in time, unix time in seconds (represented as a float with millisecond precision if that's enabled)
	// while X-RateLimit-Reset-After is a duration after the current time the ratelimit resets in seconds (represented as a float with millisecond precision if that's enabled)
	// reset-after is a newer addition, as well as millisecond precision
	//
	// The original implementation used the fixed time "reset" header and the date header to avoid any need to synchronize the system time, but since the date header
	// does not provide millisecond precision, it's somewhat inaccurate for fast ratelimits (such as the react ones with 250ms/1)
	// The reset-after was found to be more reliable, even my dev case from europe over wifi, so that's why i switched to that.
	//
	// You could argue that syncronizing the system time and using the fixed time "reset" header instead is more reliable
	// but if your time becomes out of sync by just 1 second you will be hit with a wave of 429's and with discords new strict limits on those,
	// you could very well get temp banned easily for a hour if you're a big bot, making thousands of requests every minute.
	//
	// So reset-after is the best and most reliable choice here, at-least as a default.
	resetAfter := headers.Get("X-RateLimit-Reset-After")

	// Update global and per bucket reset time if the proper headers are available
	// If global is set, then it will block all buckets until after Retry-After
	// If Retry-After without global is provided it will use that for the new reset
	// time since it's more accurate than X-RateLimit-Reset.
	retryAfter := headers.Get("Retry-After")
	if retryAfter != "" {

		dur, err := parseResetAfterDur(retryAfter)
		if err != nil {
			return err
		}

		resetAt := time.Now().Add(dur)

		// Lock either this single bucket or all buckets
		global := headers.Get("X-RateLimit-Global")
		if global != "" {
			atomic.StoreInt64(b.global, resetAt.UnixNano())
		} else {
			b.reset = resetAt
		}
	} else if resetAfter != "" {
		dur, err := parseResetAfterDur(resetAfter)
		if err != nil {
			return err
		}

		b.reset = time.Now().Add(dur)
	}

	// Udpate remaining if header is present
	remaining := headers.Get("X-RateLimit-Remaining")
	if remaining != "" {
		parsedRemaining, err := strconv.ParseInt(remaining, 10, 32)
		if err != nil {
			return err
		}
		b.Remaining = int(parsedRemaining)
	}

	return nil
}

func parseResetAfterDur(in string) (time.Duration, error) {
	resetAfterParsed, err := strconv.ParseFloat(in, 64)
	if err != nil {
		return 0, err
	}

	return time.Millisecond * time.Duration(resetAfterParsed*1000), nil
}
