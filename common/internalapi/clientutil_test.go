package internalapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUnresponsiveNodeTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)

	oldRead, oldWrite := readClient.Timeout, writeClient.Timeout
	readClient.Timeout, writeClient.Timeout = 200*time.Millisecond, 200*time.Millisecond
	defer func() { readClient.Timeout, writeClient.Timeout = oldRead, oldWrite }()

	addr := strings.TrimPrefix(srv.URL, "http://")
	for name, call := range map[string]func() error{
		"get":  func() error { var dest any; return GetWithAddress(addr, "guild", &dest) },
		"post": func() error { return PostWithAddress(addr, "send", nil, nil) },
	} {
		started := time.Now()
		if err := call(); err == nil {
			t.Errorf("%s: expected an error from a node that never responds", name)
		}
		if took := time.Since(started); took > 2*time.Second {
			t.Errorf("%s: waited %s on an unresponsive node", name, took)
		}
	}
}

func TestResponsiveNodeStillWorks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeJson(w, r, map[string]int{"n": 1})
	}))
	defer srv.Close()

	var dest map[string]int
	if err := GetWithAddress(strings.TrimPrefix(srv.URL, "http://"), "x", &dest); err != nil || dest["n"] != 1 {
		t.Fatalf("got %v, %v", dest, err)
	}
}
