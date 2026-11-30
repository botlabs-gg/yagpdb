package rss

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFeedDomain(t *testing.T) {
	cases := map[string]string{
		"https://example.com/feed.xml":           "example.com",
		"https://blog.example.com/feed":          "example.com",
		"https://WWW.Example.COM./rss":           "example.com",
		" https://news.bbc.co.uk/rss.xml ":       "bbc.co.uk",
		"https://alice.github.io/feed.xml":       "alice.github.io",
		"https://bob.github.io/feed.xml":         "bob.github.io",
		"http://203.0.113.7:8080/feed":           "203.0.113.7",
		"https://m.youtube.com/feeds/videos.xml": "youtube.com",
	}

	for in, want := range cases {
		if got := feedDomain(in); got != want {
			t.Errorf("feedDomain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckFeedDomainAllowed(t *testing.T) {
	blocked := []string{
		"https://www.youtube.com/feeds/videos.xml?channel_id=abc",
		"https://youtu.be/abc",
		"https://old.reddit.com/r/golang/.rss",
		"https://www.reddit.com/r/golang/.rss",
		"https://redd.it/abc",
		"https://www.twitch.tv/somebody",
	}
	for _, u := range blocked {
		if checkFeedDomainAllowed(u) == nil {
			t.Errorf("expected %q to be blocked", u)
		}
	}

	allowed := []string{
		"https://example.com/feed.xml",
		"https://notyoutube.com/feed",
		"https://youtube.com.example.org/feed",
	}
	for _, u := range allowed {
		if err := checkFeedDomainAllowed(u); err != nil {
			t.Errorf("expected %q to be allowed, got %v", u, err)
		}
	}
}

func TestFetchFeedRefusesRedirectToDedicatedFeedSite(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://www.youtube.com/feeds/videos.xml?channel_id=abc", http.StatusFound)
	}))
	defer server.Close()

	if _, err := fetchFeed(t.Context(), server.URL, nil); err == nil {
		t.Fatal("expected the redirect to youtube to be refused")
	}
}
