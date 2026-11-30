package rss

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/common"
)

// countingServer answers every request with status and testFeedBody, and counts them
func countingServer(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		w.Write([]byte(testFeedBody))
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func closedURL(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return "http://" + addr
}

func doFeedRequest(t *testing.T, clients *feedClients, target string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := clients.do(req)
	if resp != nil {
		t.Cleanup(func() { resp.Body.Close() })
	}
	return resp, err
}

func TestFeedFetchPrefersProxy(t *testing.T) {
	proxy, proxyCalls := countingServer(t, http.StatusOK)
	target, targetCalls := countingServer(t, http.StatusOK)

	resp, err := doFeedRequest(t, newFeedClients(proxy.URL), target.URL)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected a 200 through the proxy, got %v %v", resp, err)
	}
	if proxyCalls.Load() != 1 || targetCalls.Load() != 0 {
		t.Errorf("expected only the proxy to be used, proxy %d direct %d", proxyCalls.Load(), targetCalls.Load())
	}
}

func TestFeedFetchFallsBackToDirect(t *testing.T) {
	t.Run("proxy down", func(t *testing.T) {
		target, targetCalls := countingServer(t, http.StatusOK)
		resp, err := doFeedRequest(t, newFeedClients(closedURL(t)), target.URL)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected the direct fetch to succeed, got %v %v", resp, err)
		}
		if targetCalls.Load() != 1 {
			t.Errorf("expected one direct request, got %d", targetCalls.Load())
		}
	})

	t.Run("forbidden through the proxy", func(t *testing.T) {
		proxy, _ := countingServer(t, http.StatusForbidden)
		target, targetCalls := countingServer(t, http.StatusOK)
		resp, err := doFeedRequest(t, newFeedClients(proxy.URL), target.URL)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected the direct fetch to succeed, got %v %v", resp, err)
		}
		if targetCalls.Load() != 1 {
			t.Errorf("expected one direct request, got %d", targetCalls.Load())
		}
	})

	t.Run("proxy can't reach an https host", func(t *testing.T) {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "Proxy Error: Destination host connect timeout", http.StatusBadGateway)
		}))
		defer proxy.Close()

		var targetCalls atomic.Int32
		target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetCalls.Add(1)
			w.Write([]byte(testFeedBody))
		}))
		defer target.Close()

		clients := newFeedClients(proxy.URL)
		clients.direct.Transport.(*http.Transport).TLSClientConfig = target.Client().Transport.(*http.Transport).TLSClientConfig.Clone()

		resp, err := doFeedRequest(t, clients, target.URL)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected the direct fetch to succeed, got %v %v", resp, err)
		}
		if targetCalls.Load() != 1 {
			t.Errorf("expected one direct request, got %d", targetCalls.Load())
		}
	})
}

func TestFeedFetchStaysOnProxy(t *testing.T) {
	proxy, _ := countingServer(t, http.StatusTooManyRequests)
	target, targetCalls := countingServer(t, http.StatusOK)

	resp, err := doFeedRequest(t, newFeedClients(proxy.URL), target.URL)
	if err != nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected the proxied 429 as is, got %v %v", resp, err)
	}
	if targetCalls.Load() != 0 {
		t.Error("a rate limited fetch was retried directly")
	}
}

func TestDirectFallbackRefusesPrivateAddresses(t *testing.T) {
	feedDialContext = common.PublicOnlyDialContext
	defer func() { feedDialContext = (&net.Dialer{}).DialContext }()

	target, targetCalls := countingServer(t, http.StatusOK)
	_, err := doFeedRequest(t, newFeedClients(closedURL(t)), target.URL)
	if !errors.Is(err, common.ErrBlockedAddress) {
		t.Fatalf("expected the direct fallback to refuse loopback, got %v", err)
	}
	if targetCalls.Load() != 0 {
		t.Error("the direct fallback reached a private address")
	}
}

func TestFeedFetchWithoutProxyIsDirect(t *testing.T) {
	target, targetCalls := countingServer(t, http.StatusOK)

	resp, err := doFeedRequest(t, newFeedClients(""), target.URL)
	if err != nil || resp.StatusCode != http.StatusOK || targetCalls.Load() != 1 {
		t.Fatalf("expected one direct fetch, got %v %v, %d calls", resp, err, targetCalls.Load())
	}
}
