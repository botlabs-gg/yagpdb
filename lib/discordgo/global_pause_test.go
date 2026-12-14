package discordgo

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestClearGlobalTriggeredKeepsNewerPause(t *testing.T) {
	rl := NewRatelimiter()
	until := time.Now().Add(time.Hour)
	rl.SetGlobalTriggered(until)

	if rl.ClearGlobalTriggered(until.Add(-time.Minute)) {
		t.Fatal("a pause that was extended must not be lifted by a probe of the older one")
	}
	if !rl.ClearGlobalTriggered(until) {
		t.Fatal("expected the pause to be lifted")
	}
	if rl.GlobalTriggeredUntil().After(time.Now()) {
		t.Fatal("pause still active after being lifted")
	}
}

func TestWaitingRequestsResumeWhenPauseIsLifted(t *testing.T) {
	rl := NewRatelimiter()
	until := time.Now().Add(time.Hour)
	rl.SetGlobalTriggered(until)

	locked := make(chan struct{})
	go func() {
		b, id := rl.LockBucket("waiting")
		b.Release(nil, id)
		close(locked)
	}()

	time.Sleep(100 * time.Millisecond)
	rl.ClearGlobalTriggered(until)

	select {
	case <-locked:
	case <-time.After(3 * time.Second):
		t.Fatal("request kept waiting after the pause was lifted")
	}
}

type pathStatusTransport map[string]int

func (p pathStatusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	code, ok := p[strings.TrimPrefix(req.URL.String(), EndpointAPI)]
	if !ok {
		code = http.StatusOK
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: req}, nil
}

func TestProbeAPIReachable(t *testing.T) {
	s := testSession(t, pathStatusTransport{})
	s.Ratelimiter.SetGlobalTriggered(time.Now().Add(time.Hour))

	done := make(chan bool, 1)
	go func() { done <- s.ProbeAPIReachable("gateway") }()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("expected a 200 to count as reachable")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("probe waited on the global pause")
	}

	s.Client = &http.Client{Transport: pathStatusTransport{"webhooks/0": http.StatusNotFound}}
	if !s.ProbeAPIReachable("gateway", "webhooks/0") {
		t.Fatal("an error from discord for a made up id means the block is gone")
	}

	s.Client = &http.Client{Transport: pathStatusTransport{"webhooks/0": http.StatusTooManyRequests}}
	if s.ProbeAPIReachable("gateway", "webhooks/0") {
		t.Fatal("a 429 on any probed path must keep the pause")
	}
}
