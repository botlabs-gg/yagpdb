package rss

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/mediocregopher/radix/v3"
	"github.com/mmcdole/gofeed"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var metricProxyFallbacks = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "yagpdb_rss_proxy_fallbacks_total",
	Help: "RSS feed fetches retried through the proxy after the direct fetch failed, by result",
}, []string{"result"})

// feedState is what we remember about a feed url between polls: the validators needed
// for conditional requests, and how it has been behaving
type feedState struct {
	ETag         string
	LastModified string

	LastSuccess   time.Time
	FirstFailure  time.Time
	Failures      int
	RetryAt       time.Time
	LastError     string
	CooldownUntil time.Time
}

type fetchResult struct {
	Feed        *gofeed.Feed
	NotModified bool

	ETag         string
	LastModified string
}

type fetchError struct {
	StatusCode int
	RetryAfter time.Duration
	Err        error
	// Public explains the error to server admins, Err can carry network details that must stay in our logs
	Public string
}

func (e *fetchError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("feed host returned %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	}
	return e.Err.Error()
}

func (e *fetchError) Unwrap() error {
	return e.Err
}

// publicFeedError explains why a feed couldn't be fetched without network details such as addresses,
// proxy responses or certificate contents
func publicFeedError(err error) string {
	var blocked *blockedFeedDomainError
	if errors.As(err, &blocked) {
		return blocked.Error()
	}

	var fErr *fetchError
	if !errors.As(err, &fErr) {
		return "the feed couldn't be fetched"
	}

	switch status := fErr.StatusCode; {
	case fErr.Public != "":
		return fErr.Public
	case status == http.StatusNotFound || status == http.StatusGone:
		return fmt.Sprintf("the feed URL no longer exists (%d %s)", status, http.StatusText(status))
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Sprintf("the site refused access to the feed (%d %s)", status, http.StatusText(status))
	case status == http.StatusTooManyRequests:
		return "the site is rate limiting us (429 Too Many Requests)"
	case status >= 400 && status < 500:
		return fmt.Sprintf("the site rejected the request (%d %s)", status, statusLabel(status))
	case status >= 500:
		return fmt.Sprintf("the site is having problems (%d %s)", status, statusLabel(status))
	}
	return "the site couldn't be reached"
}

func statusLabel(status int) string {
	if text := http.StatusText(status); text != "" {
		return text
	}
	return "error"
}

// feed urls are user supplied, so direct fetches may only reach public addresses
var feedDialContext = common.PublicOnlyDialContext

// feedClients fetches feeds directly, and through the configured proxy only when that fails
type feedClients struct {
	proxy  *http.Client
	direct *http.Client
}

var (
	feedClientsOnce    sync.Once
	defaultFeedClients *feedClients
)

// getFeedClients is shared across fetches so connections are pooled and reused
func getFeedClients() *feedClients {
	feedClientsOnce.Do(func() {
		defaultFeedClients = newFeedClients(common.ConfHttpProxy.GetString())
	})
	return defaultFeedClients
}

func newFeedClients(proxy string) *feedClients {
	direct := http.DefaultTransport.(*http.Transport).Clone()
	direct.DialContext = feedDialContext
	clients := &feedClients{direct: newFeedHTTPClient(direct)}

	if proxy == "" {
		return clients
	}

	proxyURL, err := url.Parse(proxy)
	if err != nil {
		logger.WithError(err).WithField("proxy", proxy).Warn("Invalid HTTP proxy configured for RSS fetcher, fetching directly only")
		return clients
	}

	// the proxy itself is usually on a private address, its egress rules decide what is reachable
	proxied := http.DefaultTransport.(*http.Transport).Clone()
	proxied.Proxy = http.ProxyURL(proxyURL)
	clients.proxy = newFeedHTTPClient(proxied)
	return clients
}

func newFeedHTTPClient(transport *http.Transport) *http.Client {
	return &http.Client{
		Timeout:       feedFetchTimeout,
		Transport:     transport,
		CheckRedirect: checkFeedRedirect,
	}
}

// do fetches directly and retries through the proxy when the host couldn't be reached or refused us
func (c *feedClients) do(req *http.Request) (*http.Response, error) {
	resp, err := c.direct.Do(req)
	if c.proxy == nil || !shouldRetryThroughProxy(resp, err) {
		return resp, err
	}

	if resp != nil {
		drainBody(resp)
		resp.Body.Close()
	}

	directFailure := "no response"
	if err != nil {
		directFailure = err.Error()
	} else if resp != nil {
		directFailure = resp.Status
	}

	proxyResp, proxyErr := c.proxy.Do(req.Clone(req.Context()))

	l := logger.WithField("host", req.URL.Host).WithField("direct", directFailure)
	switch {
	case proxyErr != nil:
		metricProxyFallbacks.With(prometheus.Labels{"result": "error"}).Inc()
		l.WithError(proxyErr).Info("RSS feed fetch failed directly and through the proxy")
	default:
		metricProxyFallbacks.With(prometheus.Labels{"result": "ok"}).Inc()
		l.WithField("proxy", proxyResp.Status).Info("RSS feed fetch failed directly, retried through the proxy")
	}
	return proxyResp, proxyErr
}

// shouldRetryThroughProxy is true when the direct fetch got no response, or a 403 that may be a block on our
// address. A 429 is left alone, retrying it from another address would dodge the host's rate limit, and so are
// blocked domains and private addresses, which aren't allowed through either route.
func shouldRetryThroughProxy(resp *http.Response, err error) bool {
	if err != nil {
		var blocked *blockedFeedDomainError
		return !errors.As(err, &blocked) && !errors.Is(err, common.ErrBlockedAddress)
	}
	return resp.StatusCode == http.StatusForbidden
}

func checkFeedRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return checkFeedDomainAllowed(req.URL.String())
}

// fetchFeed fetches and parses a feed url. when state carries validators from an earlier
// fetch they're sent along, and a 304 comes back as a result with NotModified set.
// every error it returns is a *fetchError.
func fetchFeed(ctx context.Context, feedURL string, state *feedState) (*fetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, &fetchError{Err: err, Public: "the feed URL isn't valid"}
	}

	req.Header.Set("User-Agent", feedUserAgent)
	req.Header.Set("Accept", feedAccept)
	if state != nil {
		if state.ETag != "" {
			req.Header.Set("If-None-Match", state.ETag)
		}
		if state.LastModified != "" {
			req.Header.Set("If-Modified-Since", state.LastModified)
		}
	}

	resp, err := getFeedClients().do(req)
	if err != nil {
		return nil, &fetchError{Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		drainBody(resp)
		return &fetchResult{NotModified: true}, nil
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		drainBody(resp)
		return nil, &fetchError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
	}

	// a feed that doesn't fit in memory is a feed we don't post
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedSize+1))
	if err != nil {
		return nil, &fetchError{Err: err, Public: "the site stopped sending the feed partway through"}
	}
	if len(body) > maxFeedSize {
		tooBig := fmt.Sprintf("the feed is bigger than the %dMB limit", maxFeedSize>>20)
		return nil, &fetchError{Err: errors.New(tooBig), Public: tooBig}
	}

	feed, err := gofeed.NewParser().Parse(bytes.NewReader(body))
	if errors.Is(err, gofeed.ErrFeedTypeNotDetected) {
		notFeed := fmt.Sprintf("the URL returned %s instead of an RSS, Atom or JSON feed", describeContentType(resp.Header.Get("Content-Type")))
		return nil, &fetchError{Err: errors.New(notFeed), Public: notFeed}
	}
	if err != nil {
		return nil, &fetchError{Err: err, Public: "the feed couldn't be read, it isn't valid RSS, Atom or JSON"}
	}

	return &fetchResult{
		Feed:         feed,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	}, nil
}

func describeContentType(header string) string {
	mediaType, _, err := mime.ParseMediaType(header)
	switch {
	case err != nil || mediaType == "":
		return "something else"
	case mediaType == "text/html":
		return "a web page"
	}
	return mediaType
}

// drainBody reads the leftovers of a response we're not parsing, so the connection
// can go back in the pool instead of being torn down
func drainBody(resp *http.Response) {
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
}

// parseRetryAfter reads a Retry-After header in either of its two forms
func parseRetryAfter(header string) time.Duration {
	if header == "" {
		return 0
	}

	if seconds, err := strconv.Atoi(header); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}

	if at, err := http.ParseTime(header); err == nil {
		if until := time.Until(at); until > 0 {
			return until
		}
	}

	return 0
}

func feedStateKey(feedURL string) string {
	return "rss:feed_state:" + md5Hash(feedURL)
}

// LoadFeedState always returns usable state, even when redis is unavailable
func LoadFeedState(feedURL string) (*feedState, error) {
	var raw map[string]string
	if err := common.RedisPool.Do(radix.Cmd(&raw, "HGETALL", feedStateKey(feedURL))); err != nil {
		return &feedState{}, err
	}

	failures, _ := strconv.Atoi(raw["failures"])
	return &feedState{
		ETag:          raw["etag"],
		LastModified:  raw["last_modified"],
		LastError:     raw["last_error"],
		LastSuccess:   parseUnix(raw["last_success"]),
		FirstFailure:  parseUnix(raw["first_failure"]),
		Failures:      failures,
		RetryAt:       parseUnix(raw["retry_at"]),
		CooldownUntil: parseUnix(raw["cooldown_until"]),
	}, nil
}

func saveFeedState(feedURL string, set map[string]string, unset ...string) {
	key := feedStateKey(feedURL)

	actions := make([]radix.CmdAction, 0, 3)
	if len(set) > 0 {
		args := make([]string, 0, len(set)*2+1)
		args = append(args, key)
		for field, value := range set {
			args = append(args, field, value)
		}
		actions = append(actions, radix.Cmd(nil, "HSET", args...))
	}
	if len(unset) > 0 {
		actions = append(actions, radix.Cmd(nil, "HDEL", append([]string{key}, unset...)...))
	}
	actions = append(actions, radix.FlatCmd(nil, "EXPIRE", key, int(feedStateTTL.Seconds())))

	if err := common.RedisPool.Do(radix.Pipeline(actions...)); err != nil {
		logger.WithError(err).WithField("url", feedURL).Warn("Failed saving RSS feed state")
	}
}

// recordFetchSuccess stores the validators for the next conditional request and clears
// the failure bookkeeping, giving the feed a fresh grace period if it breaks again
func recordFetchSuccess(feedURL string, res *fetchResult) {
	set := map[string]string{"last_success": formatUnix(time.Now())}
	if !res.NotModified {
		// only a full response carries validators, a 304 keeps the ones we already have
		set["etag"] = res.ETag
		set["last_modified"] = res.LastModified
	}

	saveFeedState(feedURL, set, "first_failure", "failures", "retry_at", "last_error", "cooldown_until")
}

func parseUnix(v string) time.Time {
	if v == "" {
		return time.Time{}
	}

	sec, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

func formatUnix(t time.Time) string {
	return strconv.FormatInt(t.Unix(), 10)
}
