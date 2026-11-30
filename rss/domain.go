package rss

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/mediocregopher/radix/v3"
	"golang.org/x/net/publicsuffix"
)

// dedicatedFeedDomains are sites with their own feed plugin, which posts them far better than their RSS does
var dedicatedFeedDomains = map[string]string{
	"youtube.com": "YouTube",
	"youtu.be":    "YouTube",
	"reddit.com":  "Reddit",
	"redd.it":     "Reddit",
	"twitch.tv":   "Twitch",
}

// feedDomain returns the registrable domain of a feed url, so blog.example.com and example.com share one
// rate limit while separate sites under a public suffix such as github.io stay apart
func feedDomain(feedURL string) string {
	u, err := url.Parse(strings.TrimSpace(feedURL))
	if err != nil {
		return feedURL
	}

	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || net.ParseIP(host) != nil {
		return host
	}

	if domain, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return domain
	}
	return host
}

type blockedFeedDomainError struct {
	name string
}

func (e *blockedFeedDomainError) Error() string {
	return fmt.Sprintf("%s isn't supported in RSS feeds, use the %s feed instead", e.name, e.name)
}

// checkFeedDomainAllowed returns an error naming the dedicated feed to use for sites that have one
func checkFeedDomainAllowed(feedURL string) error {
	if name, ok := dedicatedFeedDomains[feedDomain(feedURL)]; ok {
		return &blockedFeedDomainError{name: name}
	}
	return nil
}

func domainCooldownKey(domain string) string {
	return "rss:domain_cooldown:" + domain
}

func setDomainCooldown(domain string, until time.Time) {
	ttl := time.Until(until)
	if ttl <= 0 {
		return
	}

	err := common.RedisPool.Do(radix.FlatCmd(nil, "SET", domainCooldownKey(domain), formatUnix(until), "PX", ttl.Milliseconds()))
	if err != nil {
		logger.WithError(err).WithField("domain", domain).Warn("Failed saving RSS domain cooldown")
	}
}

// domainCooldownUntil returns when the domain may be fetched again, or the zero time if it isn't cooling down
func domainCooldownUntil(domain string) time.Time {
	var raw string
	if err := common.RedisPool.Do(radix.Cmd(&raw, "GET", domainCooldownKey(domain))); err != nil {
		return time.Time{}
	}

	until := parseUnix(raw)
	if until.Before(time.Now()) {
		return time.Time{}
	}
	return until
}
