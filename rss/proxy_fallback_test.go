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

func TestFeedFetchPrefersDirect(t *testing.T) {
	proxy, proxyCalls := countingServer(t, http.StatusOK)
	target, targetCalls := countingServer(t, http.StatusOK)

	resp, err := doFeedRequest(t, newFeedClients(proxy.URL), target.URL)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected a direct 200, got %v %v", resp, err)
	}
	if targetCalls.Load() != 1 || proxyCalls.Load() != 0 {
		t.Errorf("expected only the direct fetch, direct %d proxy %d", targetCalls.Load(), proxyCalls.Load())
	}
}

func TestFeedFetchFallsBackToProxy(t *testing.T) {
	t.Run("host unreachable directly", func(t *testing.T) {
		proxy, proxyCalls := countingServer(t, http.StatusOK)
		resp, err := doFeedRequest(t, newFeedClients(proxy.URL), closedURL(t))
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected the proxied fetch to succeed, got %v %v", resp, err)
		}
		if proxyCalls.Load() != 1 {
			t.Errorf("expected one proxied request, got %d", proxyCalls.Load())
		}
	})

	t.Run("forbidden directly", func(t *testing.T) {
		proxy, proxyCalls := countingServer(t, http.StatusOK)
		target, targetCalls := countingServer(t, http.StatusForbidden)
		resp, err := doFeedRequest(t, newFeedClients(proxy.URL), target.URL)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected the proxied fetch to succeed, got %v %v", resp, err)
		}
		if targetCalls.Load() != 1 || proxyCalls.Load() != 1 {
			t.Errorf("expected one request each way, direct %d proxy %d", targetCalls.Load(), proxyCalls.Load())
		}
	})

	t.Run("proxy down too", func(t *testing.T) {
		_, err := doFeedRequest(t, newFeedClients(closedURL(t)), closedURL(t))
		if err == nil {
			t.Fatal("expected an error when neither route works")
		}
	})
}

func TestFeedFetchStaysDirect(t *testing.T) {
	proxy, proxyCalls := countingServer(t, http.StatusOK)
	target, _ := countingServer(t, http.StatusTooManyRequests)

	resp, err := doFeedRequest(t, newFeedClients(proxy.URL), target.URL)
	if err != nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected the direct 429 as is, got %v %v", resp, err)
	}
	if proxyCalls.Load() != 0 {
		t.Error("a rate limited fetch was retried through the proxy")
	}
}

func TestPrivateAddressesAreNotRetriedThroughProxy(t *testing.T) {
	feedDialContext = common.PublicOnlyDialContext
	defer func() { feedDialContext = (&net.Dialer{}).DialContext }()

	proxy, proxyCalls := countingServer(t, http.StatusOK)
	target, targetCalls := countingServer(t, http.StatusOK)
	_, err := doFeedRequest(t, newFeedClients(proxy.URL), target.URL)
	if !errors.Is(err, common.ErrBlockedAddress) {
		t.Fatalf("expected the direct fetch to refuse loopback, got %v", err)
	}
	if targetCalls.Load() != 0 || proxyCalls.Load() != 0 {
		t.Errorf("a private address was fetched, direct %d proxy %d", targetCalls.Load(), proxyCalls.Load())
	}
}

func TestFeedFetchWithoutProxyIsDirect(t *testing.T) {
	target, targetCalls := countingServer(t, http.StatusForbidden)

	resp, err := doFeedRequest(t, newFeedClients(""), target.URL)
	if err != nil || resp.StatusCode != http.StatusForbidden || targetCalls.Load() != 1 {
		t.Fatalf("expected the direct 403 as is, got %v %v, %d calls", resp, err, targetCalls.Load())
	}
}
