package discordgo

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/errors"
)

type fakeTransport struct {
	requests int32
	handle   func(*http.Request)
}

func (f *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	atomic.AddInt32(&f.requests, 1)
	if f.handle != nil {
		f.handle(req)
	}
	return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: req}, nil
}

func testSession(t *testing.T, transport http.RoundTripper) *Session {
	t.Helper()
	s, err := New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	s.Client = &http.Client{Transport: transport}
	return s
}

func TestInteractionCallbacksDoNotWaitOnEachOther(t *testing.T) {
	release := make(chan struct{})
	slowID := interactionIDAt(time.Now())
	fastID := slowID + 1

	transport := &fakeTransport{handle: func(req *http.Request) {
		if strings.Contains(req.URL.Path, StrID(slowID)) {
			<-release
		}
	}}
	s := testSession(t, transport)
	defer close(release)

	go s.CreateInteractionResponse(slowID, "slow", &InteractionResponse{Type: InteractionResponseDeferredChannelMessageWithSource})
	time.Sleep(50 * time.Millisecond)

	done := make(chan error, 1)
	go func() {
		done <- s.CreateInteractionResponse(fastID, "fast", &InteractionResponse{Type: InteractionResponseDeferredChannelMessageWithSource})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a response waited on another interaction's response")
	}
}

func TestInteractionCallbackDroppedWhenItExpiresWhileWaiting(t *testing.T) {
	transport := &fakeTransport{}
	s := testSession(t, transport)

	id := interactionIDAt(time.Now().Add(-InteractionResponseDeadline + 100*time.Millisecond))
	bucket := s.Ratelimiter.GetBucketWithDeadline(EndpointInteractionCallback(id, ""), interactionCreatedAt(id).Add(InteractionResponseDeadline))
	lockID := s.Ratelimiter.LockBucketObject(bucket)
	go func() {
		time.Sleep(300 * time.Millisecond)
		bucket.Release(nil, lockID)
	}()

	err := s.CreateInteractionResponse(id, "token", &InteractionResponse{Type: InteractionResponseDeferredChannelMessageWithSource})
	if err != ErrInteractionExpired {
		t.Fatalf("expected ErrInteractionExpired, got %v", err)
	}
	if n := atomic.LoadInt32(&transport.requests); n != 0 {
		t.Fatalf("expired response was still sent %d times", n)
	}
}

func TestSweepRemovesOnlyIdleUnlockedBuckets(t *testing.T) {
	rl := NewRatelimiter()
	idle := rl.GetBucket("idle")
	rl.GetBucket("recent")
	held := rl.GetBucket("held")
	waiting := rl.GetBucket("waiting")

	old := time.Now().Add(-2 * bucketIdleTTL).UnixNano()
	atomic.StoreInt64(&idle.lastUsed, old)
	atomic.StoreInt64(&held.lastUsed, old)
	atomic.StoreInt64(&waiting.lastUsed, old)
	waiting.reset = time.Now().Add(time.Minute)
	held.Lock()
	defer held.Unlock()

	rl.lastSweep = time.Time{}
	rl.GetBucket("trigger")

	if _, ok := rl.buckets["idle"]; ok {
		t.Error("idle bucket was not removed")
	}
	for _, key := range []string{"recent", "held", "waiting", "trigger"} {
		if _, ok := rl.buckets[key]; !ok {
			t.Errorf("bucket %q should have been kept", key)
		}
	}
}

func TestIsInteractionGone(t *testing.T) {
	restErr := func(code int) error {
		return &RESTError{Message: &APIErrorMessage{Code: code}}
	}

	cases := []struct {
		err  error
		gone bool
	}{
		{nil, false},
		{ErrInteractionExpired, true},
		{errors.WithMessage(ErrInteractionExpired, "wrapped"), true},
		{restErr(ErrCodeUnknownInteraction), true},
		{restErr(ErrCodeUnknownWebhook), true},
		{restErr(ErrCodeMissingPermissions), false},
		{errors.New("other"), false},
	}
	for _, c := range cases {
		if got := IsInteractionGone(c.err); got != c.gone {
			t.Errorf("IsInteractionGone(%v) = %v, want %v", c.err, got, c.gone)
		}
	}
}
